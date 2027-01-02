# 0.23.0: fiskaltrust gets the start of the sale (ut-docs#9086)

- Source: fiskaltrust, "Moment of a charge item" (Germany): the earliest `Moment` is the start of the sale and comes back as `<vorgangsbeginn>`.
- Tests first; with the change switched off, three tests fail (times of the lines, sums, production gate).
- Not proven: no sandbox call was made for this. To show: a sale with two minutes between first line and payment comes back with that start, and the export has it as `BON_START`; a time before a change of the VAT rate. Only then `ProductionMomentsProven` becomes true.
- A return and a cancellation carry no `Moment`.

Independent review 2027-01-02: ship. Without times the request is unchanged. A wrong or unreadable time never costs a signature. Returns and cancellations carry no start. Production sends none until the sandbox run has proven it.
