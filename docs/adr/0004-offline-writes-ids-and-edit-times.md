# Offline writes: web-picked ids and per-field edit times

The web now sends every write through an Outbox queue on the device and resends until corefinance confirms it ([coregateway ADR-0009](https://github.com/ejsadiarin/coregateway/blob/main/docs/adr/0009-offline-writes-go-through-an-outbox-queue.md)). An expense or income may arrive hours after it was made, more than once, and after another device edited it.

1. **Creating an expense, income or tag takes the web's id.** The create accepts an optional `id`. Not a UUID, or the nil UUID, is **400**; an id the owner already holds returns that record as it is (**200**), so a resend changes nothing; an id another owner holds is a plain **409**. Without it, corefinance picks the id as before.
2. **The latest edit wins, field by field.** Expenses and incomes keep an edit time per field. A write carries the device's edit time for each field it changes, capped at corefinance's now; a field applies only when its edit time is at or after the stored one, so on a tie the write that arrives last wins. Only a write with `edited_at` is a partial edit; one without it is a whole-record edit made now, as before, so a client that clears a field by leaving it out keeps working. A record's conversion follows ADR-0003 on whatever fields win: a winning currency or date change fetches a new rate.
3. **A delete wins.** An edit to a record that is gone is **404**, which the web shows as deleted on another device.

Exchange rates stay as ADR-0003 has them: a record made offline is converted when it reaches corefinance, at the rate for its own date. If no rate can be fetched (**502**), nothing is written and the web retries; it does not count as refused.

**Considered options**: one edit time per record (rejected: an amount fixed on the phone and a category changed on the laptop would lose one); converting on the device with the rates it last saved (rejected: the stored rate must be the one for the record's date, which the device may not have).

**Consequences**: one migration adds the edit-time column to expenses and incomes; a tag's id needs no migration. Rule entries the worker writes are unaffected; an owner's edit to an entry is an edit like any other (`user_edited_at` stays as ADR-0001 has it).
