# The owner can set a record's pesos or rate

A record in another currency was always converted at the provider's rate (ADR-0003, ADR-0006). That isn't always what changed hands: a money changer has its own rate and fee, and a card charge for a dollar subscription includes tax and the card's fee. The owner wants the record to say what they really paid or got (coregateway#304).

1. **One field, `own_conversion`, on creates and edits of expenses and incomes.** It takes `amount_php` or `rate`, not both; the other is worked out. It merges like any other field (ADR-0004), and being one field, two devices can't leave pesos from one beside a rate from the other.
2. **Pesos are stored exactly as given.** The rate worked out from them is rounded to 8 places, so converting back could miss by a centavo; nothing does unless the amount changes.
3. **`own_rate` marks such a record.** Its rate date is the record's date. Without the mark, an edit couldn't tell a rate to keep from one to fetch again.
4. **A new date keeps the owner's pesos; a new amount keeps their rate; a new currency ends it.** Carrying `own_conversion` empty or null goes back to the provider's rate for the record's date. A write that doesn't know the field leaves it alone.
5. **A PHP record has none.** Creating one is 400. An edit that meets a record another device has made PHP drops it, since refusing would lose the rest of the edit.
6. **No rate is fetched for it**, so such a record saves during an outage. Its currency must still be a supported one.
7. **A share paid on such an expense uses the expense's rate**: what a friend owes is a part of what was really charged. One already paid keeps its pesos.
8. **Rules have none.** Each entry converts at its due date, and the owner sets the pesos on the entry.
9. **Export and import carry `own_rate`**; a file without it means no.

**Considered**: separate `amount_php` and `exchange_rate` fields on a write, which could disagree and merge apart; a usual extra % on rules, which the owner didn't want, because the final price already includes tax.
