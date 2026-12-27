# Today's records use a live rate; past dates keep the ECB's

ADR-0003 took every rate from the ECB (frankfurter.dev). The ECB publishes once per business day, so a record saved on a Sunday used Thursday's or Friday's rate, and one saved in the Philippine morning used the day before's, however often we asked. The owner saw amounts that differ from the market (#37).

This changes ADR-0003's second decision; the others stand.

1. **A record dated today or later is converted at a live rate.** It comes from Coinbase's public list (`/v2/exchange-rates`), which needs no key, has every currency in one answer and moves within the day. "Today" is the UTC date, so a date already begun in Manila counts. The record's rate date is the UTC date the rate was fetched.
2. **Past dates keep the ECB's rate of that date.** The live source has no history we rely on.
3. **The rates are kept in memory and fetched every hour**, in the background in the API and when needed in the worker. Six hours would miss most of a day's movement; more often adds little.
4. **When the live source fails**, the last live rates stand in for up to a day, then the ECB's latest. A save waits for the live source at most 5 seconds, and not again for 5 minutes. A save fails with 502 only when the ECB fails too.
5. **The supported currencies stay the ECB's list.** The live source also lists coins.
6. **A saved rate still never moves.** Refreshing changes what the next save uses, not past totals; editing an amount on the same date keeps its rate.

`GET /rates` and `POST /rates/refresh` give the web the same rates, so an estimate there matches what a save stores. `LIVE_RATE_URL=off` goes back to the ECB alone.

**Considered**: Open Exchange Rates and Fixer, hourly but with a key to look after; ExchangeRate-API's open endpoint and fawazahmed0's list, both daily; Frankfurter v2, more central banks but still daily.

**Consequences**: two records of the same day can have different rates, as two card payments do. Both pods need egress to `api.coinbase.com`; without it they fall back to the ECB. Coinbase documents no update frequency or rate limit for this endpoint; one call an hour is far below any likely one.
