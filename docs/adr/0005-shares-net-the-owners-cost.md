# Shares on an expense; reports count the owner's cost

A bill the owner fronts for friends counted in full against them, while the
reimbursement income was left out of report income (ADR-0002, decision 3):
the money came back, but no report could put it against the right bill. A
reimbursement now can name what it pays back through a **share** on the
expense, and every report counts the owner's cost. This supersedes ADR-0002
decision 3.

- **A share is a child row of an expense** (`expense_shares`): a free-text
  name and an amount in the expense's currency. The shares of one expense add
  up to no more than its amount; a write that would exceed it is refused.
- **Shares keep the order they were entered in;** the shares one write adds are
  stamped with `clock_timestamp()` so listing by `created_at` keeps it.
- **Paying a share links it to a reimbursement income.** Marking a share paid
  creates an ordinary income in the `reimbursement` category for the share's
  amount, dated today in the owner's zone by default (a past date can be
  given), and stores its id on the share. Unmarking deletes that income. The
  app never adds or removes money on its own; one payment per share in v1, so
  a partial payment edits the share down and adds another for the rest.
- **Paid shares are settled money.** Deleting or skipping the expense is
  refused while any share is paid, naming the shares in the error. A paid
  share cannot be removed or rewritten either: unmark it first. Unpaid shares
  are deleted with the expense. Marking a share paid on a skipped expense is
  refused, since the expense counts nowhere. The reimbursement income that
  pays a share is held the same way from the incomes side: changing its
  category, amount or currency, skipping it or deleting it is refused, naming
  the share; its date and text stay editable. A rule's schedule change treats
  an entry with shares as edited by the owner, so it is reported for review
  instead of skipped, and its skip never lands on an expense with a paid
  share.
- **Reports net paid shares on the expense's date,** at the expense's fixed
  rate and in its category and priority: summary and trend expenses, net,
  savings rate, 50/30/20, category breakdown, period budget spent, cash flow
  spent and average daily spend. A reimbursement that arrives later corrects
  the bill's own period; the later period does not drop. The category
  breakdown still adds up to total expenses. `expense_owner_costs` is the one
  SQL view those reads share.
- **Money on hand stays cash-real:** the full bill on its date, and the
  reimbursement income on its own date. Reports and cash can therefore
  differ by the reimbursement still in flight.
- **Unlinked reimbursements keep their old behaviour.** An income in the
  reimbursement category with no share behind it is still out of report
  income, still reported as its own figure, and still netted where `netSpend`
  already netted it. Existing data needs no migration; attaching an existing
  income to a share is left for later.
- **The API carries the shares with the expense.** Create and update take a
  full `shares` list (existing shares keep their id), responses add `shares`,
  `paid_back`, `still_owed` and `owner_cost`, and
  `PUT /expenses/{id}/shares/{share_id}/paid` marks one paid or unpaid with
  an optional date. The web ticks shares off on the expense's Feed card and
  shows the card at the owner's cost (the bill struck beside it once any
  share is paid); it syncs the new reimbursement's Feed note at once, and
  removes it when the share is unmarked. The bill's own amount never changes:
  money on hand needs the full amount that left the owner's account. The budget export carries the shares and the income link,
  so an import keeps the payment attached; a link to an income the file leaves
  out imports as unpaid.

**Consequences**: deleting an expense with paid shares needs an explicit
unmark first. A foreign-currency reimbursement is netted into the bill at the
bill's rate, while money on hand counts the income at its own date's rate.
Changing an expense's currency while it has shares needs the shares in the
same write.
