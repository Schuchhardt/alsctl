# Contributing

Thanks for helping. A few rules keep the project safe to use on real music:

1. **Never commit Live content.** No `.als`/`.adv`/`.adg` sets, samples, presets
   or plug-in state, yours or Ableton's factory content. Tests use the small
   synthetic fixtures in `testdata/fixtures/`, written by hand for this project.
2. **Every format fact needs evidence.** If you add knowledge about the format,
   say in `docs/format.md` which Live version you observed it in, and mark
   anything unconfirmed as a hypothesis.
3. **Lossless or nothing.** `go test ./...` must pass, and if you have a local
   corpus, `ALSCTL_CORPUS=… go test ./internal/xmltree -run Corpus` too.
4. Run `gofmt` and `go vet ./...` before sending a pull request.

By contributing you agree that your contribution is licensed under the
Apache License 2.0.
