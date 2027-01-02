---
applyTo: "**/*.go"
---
# Variable shadowing

- Flag a `:=` or `var` declaration in a nested block that shadows a variable
  from an enclosing scope when the outer variable is read after the inner
  block ends. Suggest `=` or a different name.
- Do not flag shadowing of `err` or `ctx`.
- Do not flag a variable named after its own type, such as `var requests requests`.
- Do not flag `x := x` copies or type-switch bindings.

```go
// Flag: the outer tdb is unchanged, so the handler gets the wrong database.
tdb, snaps := vm.EVMState()
if scheme != firewood.Scheme {
	tdb := triedb.NewDatabase(ethDB, cfg)
	closers = append(closers, tdb.Close)
}
register(tdb, snaps)

// Correct
if scheme != firewood.Scheme {
	tdb = triedb.NewDatabase(ethDB, cfg)
	closers = append(closers, tdb.Close)
}
```
