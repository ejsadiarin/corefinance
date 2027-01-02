# CoreFinance

Financial management microservice for Core. Handles expenses (and the shares
others owe on them), incomes, fixed categories, tags, recurring rules, amounts
in other currencies, and analytics. Vocabulary: `CONTEXT.md`; decisions:
`docs/adr/`.

It runs behind [coregateway](https://github.com/ejsadiarin/coregateway/blob/main/README.md), which signs every request it
forwards; corefinance never sees a client directly. Two programs ship from
this repo: the API (`cmd/api`, port 6969) and the worker (`cmd/worker`),
which writes rule entries as they fall due (ADR-0001). The dashboard's
**Budget** section (`web/` in coregateway) is its UI, and AI agents can read it
through [coremcp](https://github.com/ejsadiarin/coregateway/blob/main/docs/coremcp.md).

## Quick start

**The easy way: run it with everything else.** From a coregateway checkout,
its `local-up` target builds and starts corefinance, its worker, the gateway, the
other services and the dashboard, with their own Postgres. See coregateway's
[Quick start](https://github.com/ejsadiarin/coregateway/blob/main/README.md#quick-start-the-whole-stack-locally).

**Run this repo's code against that stack.** With coregateway's `local-up` target
running, a native corefinance can use the same database and gateway. Put
this in `.env`:

```sh
DATABASE_URL=postgresql://corefinance_role:cfpw@localhost:25432/coredb?sslmode=disable
MIGRATION_URL=postgresql://neondb_owner:owner@localhost:25432/coredb?sslmode=disable&options=-c%20search_path%3Dcorefinance
JWT_JWKS_URL=http://localhost:28080/.well-known/jwks.json
PORT=16969
ENV=development
```

```sh
make run                   # the API on :16969
go run ./cmd/worker        # the worker; add --once for one pass
```

The stack's gateway keeps sending dashboard traffic to its own corefinance
container, so use this to run code against real tables (and for the tests
below), not to replace the container.

## Production prerequisites

- **Database:** the `corefinance` schema and `corefinance_role`, created once
  with `internal/db/bootstrap.sql`, then the migrations. The steps, including
  the order relative to the gateway (which goes first), are in coregateway's
  [Setting up the database](https://github.com/ejsadiarin/coregateway/blob/main/README.md#setting-up-the-database).
- **The gateway:** running and reachable at `JWT_JWKS_URL`. corefinance
  refuses to start without its signing keys.
- **`.env`:** copy `.env.example`; `DATABASE_URL` (as `corefinance_role`),
  `MIGRATION_URL` (as the owner) and `JWT_JWKS_URL` are required.
- **Outbound internet** to the exchange-rate providers (`LIVE_RATE_URL`, `RATE_URL`), for records
  that aren't in PHP. With neither, saving one answers 502 (ADR-0003).
- **Two images:** `Dockerfile.corefinance-api` and
  `Dockerfile.corefinance-cron-worker`. Run `make migrate-up` before
  deploying a new image; nothing migrates at start, and an image (API or worker)
  whose newest migration has not run exits and says which. Run one worker: on Compose
  it stays up, on k3s it is a CronJob with `--once`
  ([the k3s guide](https://github.com/ejsadiarin/core-infra/blob/main/docs/homelab-k3s.md) section 15.4).
  To deploy a change to production: [coregateway's runbook](https://github.com/ejsadiarin/coregateway/blob/main/docs/runbooks/core-on-k3s.md)
  (`scripts/deploy.sh "<why>" corefinance`, from that repository).

The database is Postgres 18, in coregateway's own stack (`coredb`, port 5433;
on Neon until 2026-11-30, which is where the owner role's name,
`neondb_owner`, comes from). In `.env`:

```sh
DATABASE_URL=postgresql://corefinance_role:<password>@coredb:5433/coredb?sslmode=disable
MIGRATION_URL=postgresql://neondb_owner:<password>@coredb:5433/coredb?options=-c%20search_path%3Dcorefinance&sslmode=disable
```

`coredb` resolves inside the Compose network, and on the host with
`127.0.0.1 coredb` in `/etc/hosts`. On k3s, `DATABASE_URL` goes through the
pooler and `MIGRATION_URL` straight to the primary: [the k3s guide](https://github.com/ejsadiarin/core-infra/blob/main/docs/homelab-k3s.md) section 15.2.

On Compose the worker sleeps until the next rule falls due, at most 6 hours (15
minutes after a failed pass). On k3s it runs at five past every hour. Saving a
rule fills its due entries at once, in the API.

A rule whose exchange rate can't be had is skipped and tried again on the next
pass; the owner's other rules are filled. The worker then logs the rule and,
with `--once`, exits with 1 (ADR-0003).

No other accounts are needed. The user's timezone comes from the gateway's
token (coregateway ADR-0005).

## Project Structure

```
cmd/api/main.go              — the API
cmd/worker/main.go           — the worker
internal/server/              — HTTP server, routes
internal/expense/             — expense CRUD, search, skip, shares (ADR-0005)
internal/income/              — income CRUD, skip, occurrences
internal/category/            — the fixed expense/income category lists (ADR-0002)
internal/tag/                 — tags + tag associations
internal/recurring/           — recurring expense/income rules
internal/materialize/         — the one pass that writes rule entries (ADR-0001)
internal/ruleentry/           — the entries rules created, for review
internal/budget/              — remaining, priority groups, export and import
internal/occurred/            — the optional time a record happened
internal/fieldedits/          — an edit time per field, for offline writes (ADR-0004)
internal/stats/               — analytics (summary, trends, 50/30/20, velocity)
internal/rates/               — exchange rates: live for today, ECB for past dates (ADR-0003, ADR-0006)
internal/helper/              — shared utilities
internal/auth/                — internal JWT verification (JWKS), identity injection
internal/db/sqlc/             — generated sqlc code
internal/db/queries/          — SQL queries
internal/db/migrations/       — goose migrations (source of truth)
internal/db/bootstrap.sql     — one-time role/grants bootstrap (not a migration)
```

## Environment Variables

| Variable | Description |
|---|---|
| `DATABASE_URL` | Runtime connection, as `corefinance_role`. No `search_path`: the role has its own |
| `MIGRATION_URL` | Migrations only, as the owner `neondb_owner`, with `options=-c search_path=corefinance`. Never through a transaction-mode pooler |
| `PORT` | Server port (default: `6969`) |
| `ENV` | `development` (the default) for debug logs as text, anything else for JSON at info level |
| `DB_HOST` | PostgreSQL host (the `DB_*` variables are used only when `DATABASE_URL` is empty) |
| `DB_PORT` | PostgreSQL port |
| `DB_DATABASE` | Database name |
| `DB_USERNAME` | Database user |
| `DB_PASSWORD` | Database password |
| `JWT_ISSUER` | Expected internal JWT issuer (default: `https://gateway.internal`) |
| `JWT_AUDIENCE` | Expected internal JWT audience (default: `corefinance`) |
| `JWT_JWKS_URL` | Gateway JWKS URL (default: `https://gateway.internal/.well-known/jwks.json`) |
| `RATE_URL` | ECB rates, for past dates and as the fallback (default: `https://api.frankfurter.dev/v1`) |
| `LIVE_RATE_URL` | Live rates, for today and later (default: `https://api.coinbase.com/v2/exchange-rates?currency=USD`); `off` uses only `RATE_URL` |

## API Routes

All routes are under `/api/budget`, except the last two.

| Method | Path | Description |
|---|---|---|
| | `/expense-categories` | The fixed expense categories (GET only) |
| | `/income-categories` | The fixed income categories (GET only) |
| | `/tags/*` | Tag CRUD; `GET /tags/links` lists which records carry which tags. A name is the owner's once: creating one they have answers that tag |
| | `/expenses/*` | Expense CRUD, search, skip, check-skipped, tag management; `GET /expenses?ids=a,b,c` fetches up to 100 of yours by id, leaving out ids that don't exist or aren't yours; `PUT /expenses/{id}/shares/{share_id}/paid` marks a share paid or unpaid, which creates or deletes its reimbursement income (ADR-0005) |
| | `/incomes/*` | Income CRUD, skip, check-skipped, occurrences, tag management; `GET /incomes?ids=a,b,c` likewise |
| | `/recurring-expenses/*` | Recurring expense rule CRUD; a list holds active rules only, unless `?include=paused` |
| | `/recurring-incomes/*` | Recurring income rule CRUD, listed likewise |
| | `/stats/summary` | Financial summary |
| | `/stats/trends` | Trend data |
| | `/stats/category-breakdown` | Breakdown by category; expenses without one are a "No category" row with an empty `category_id` |
| | `/stats/savings-rate` | Savings rate |
| | `/analysis/503020` | 50/30/20 analysis by priority |
| | `/velocity` | Average monthly spending |
| | `/forecast/upcoming` | Upcoming recurring expenses |
| | `/current-total-money` | Money on hand, committed, average daily spend and runway |
| | `/period-budget` | Day/week/month budget: funded, spent, bills still due, left, safe to spend per day, previous period. `period` is `day`, `week` or `month`; `date` picks another one; `week_start=sunday` starts weeks on Sunday (default Monday) |
| | `/cash-flow` | Last N day/week/month buckets: income, spent and net, ending at today (`bucket`, `count`, and `week_start` as above) |
| | `/outlook` | The days ahead (GET, `week_start` as above): today's budget from the owner's usual week, a spending forecast, habits, the plan, trips, who owes what, and nudges. See [Outlook](#outlook) |
| | `/plan` | PUT the savings and investments balances and the salary split (four percentages adding up to 100, or none for the recommended one) |
| | `/plan/salary` | POST what was moved out of a salary (`income_id`, `savings`, `investments`): adds to the balances, once per salary |
| | `/trips/*` | POST, PUT and DELETE trips (`name`, `start_date`, `end_date`, `budget`); `PUT /trips/{id}/expenses/{expense_id}` with `included` puts an expense in or leaves it out |
| | `/nudges/dismiss` | POST a nudge's or person's `key` to dismiss it on every device |
| | `/trends/month-over-month` | Month-over-month comparison |
| | `/rates` | Live exchange rates as PHP per unit, and when they were fetched (`{base, rates, fetched_at}`); `POST /rates/refresh` fetches them now. 503 when the live source is down |
| | `/priority-groups` | Reference data (need/want/savings) |
| | `/rule-entries` | Entries recurring rules created (expenses and incomes), newest-inserted first; filters `rule_id`, `start_date`/`end_date`, `created_since` (RFC 3339), paged with `page`/`page_size` |
| | `/rule-entries/feed` | "What's new" feed of rule entries: `{entries, next}`; pass `next` back as `after`, with the same filters (`rule_id`, `start_date`/`end_date`): a cursor is only valid with the filters that produced it. Never skips an entry from a pass that commits late (prefer it over `created_since`) |
| | `/remaining` | The current month's `/period-budget` in short: `total_income` (funded), `total_expense` (spent) and `remaining` (left, bills still due taken off) |
| | `/export` | The budget part of a coregateway export, as JSON (`schemas/budget.v1.json`) |
| | `/import` | Import a budget part, at most 25 MB; `?dry_run=true` only reports. Your own file keeps its ids, another account's is copied under ids derived for you |
| | `/owner` | DELETE everything of the token's user: only the gateway can call it, for a user whose deletion is due, and it is safe to repeat (coregateway ADR-0011). A new table with a user column joins the list in `internal/erase/erase.go` |
| | `/health` | Liveness: `{"status":"up"}`, never touches the database |
| | `/ready` | Readiness: database ping + pool stats; 503 when the ping fails |

## Outlook

`internal/outlook` turns the history into what can be spent
(coregateway#242). `compute.go` is all of the arithmetic, with no clock or
database, so it is tested on made-up histories.

- **Usual week**: the median of the last 26 whole weeks of spending, without
  recurring rules' entries and trips. A median, because a few big days are
  most of anyone's spending and an average follows them. Four weeks is the
  least it needs; before that the money alone sets the budget.
- **Today's budget**: what is left of the usual week as of this morning, over
  the days left in it. The week is never more than seven thirtieths of the
  free money, so it can last 30 days.
- **Free money**: money on hand, less savings, investments, the next 30 days'
  bills and what trips still need. Income counts once it has arrived.
- **Forecast**: how every run of as many days went over the last year; low,
  mid and high are the 20th, 50th and 80th percentiles.
- **Trips** hold the expenses dated within them, except recurring ones and
  those left out by hand, and are kept out of the usual week.
- **Recommended split** of a salary: 50% everyday, 25% savings, 5% investing,
  20% fun; once savings cover a typical month, 50/15/15/20.
- **Nudges** have a key naming the one occasion, so each is told and dismissed
  once: fast spending (three days above nine in ten such stretches, and half
  again the usual), a trip near or over its budget, money low or negative, a
  salary to share out, and shares unpaid for three days.

The plan, trips and dismissals need migration 00024. Without it `/outlook`
still answers, with no plan, and their writes answer 503. The export
carries them, so exporting and importing need it too.

## Currencies

Reports are in PHP. A record in another currency keeps its own amount and
gets a PHP amount at the exchange rate of its date, fixed when it is saved, so
past totals never move (ADR-0003).

A record dated today or later uses a live rate from Coinbase's public list,
fetched every hour; a past date uses the ECB's rate of that date, from
frankfurter.dev, which also answers when the live source can't (ADR-0006).
`POST /rates/refresh` fetches the live rates at once.

When the real conversion was different (a money changer's rate, a card charge
with its fees), send `own_conversion` on the create or edit:
`{"amount_php": 5980}` for the pesos that changed hands, or `{"rate": 59.8}`.
The record then answers `own_rate: true` and keeps that conversion through a new
date; `{}` goes back to the provider's rate (ADR-0007).

## Offline writes

Creates take the web's own `id`, so a resend answers with the record already
there, and edits can carry when each field was changed, so the latest edit of
each field wins (ADR-0004).

## Timezone

Rule entries are dated in the user's timezone, which the gateway owns
(coregateway ADR-0005) and sends in the internal token's `tz` claim. Each
request records the zone its token carries as the user's last-seen zone
(`user_timezones`); a change recomputes the user's rule schedule. A token
without `tz` records nothing and uses the last-seen zone. The worker has no
token: it uses the last-seen zone too. A user no token has carried a zone for
is on UTC. corefinance never calls the gateway.

## Auth

All requests (except listed public paths) require a gateway-minted internal
JWT (`Authorization: Bearer ...`, Ed25519, verified against the gateway
JWKS). `X-User-ID` is stripped on every request and never trusted.

## Development

Go 1.26+, with [sqlc](https://sqlc.dev) and
[goose](https://github.com/pressly/goose) installed. Docker is needed for
the integration tests.

```sh
make run              # the API (make dev: live reload, needs air)
make sqlc             # after editing SQL in internal/db/queries/
make migrate-status   # what MIGRATION_URL has applied
make migrate-up
make help             # every target
```

## Testing

```sh
make test             # everything (unit + integration, needs Docker)
make test-unit        # unit only, no Docker needed
make test-integration # Docker-backed integration only (testcontainers)
make test-race        # unit tests with race detector
make check-refs       # verify README/Makefile references
```

Integration tests spin ephemeral Postgres via testcontainers
(`internal/testutil/testdb.go`).
