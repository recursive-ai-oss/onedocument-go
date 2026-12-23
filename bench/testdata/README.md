# Test files

Made with LibreOffice from the generators of this module, for the formats no program here can write. To make them again:

```
BENCH_SOURCES=/some/dir go test -run TestWriteInputs
soffice --headless --convert-to odt --outdir . /some/dir/text.docx   # rtf, doc
soffice --headless --convert-to ods --outdir . /some/dir/sheet.xlsx
soffice --headless --convert-to pptx --outdir . /some/dir/deck.fodp  # ppt
```

Made with LibreOffice 26.2.6.3 620(Build:3). Ours, under the licence of the repository.

| File | SHA-256 |
|---|---|
| `sheet.ods` | `41f00536837ed165e37b871dfcbdbe832f01c09c19895ae0cdd3e3eda8ee5795` |
| `text.odt` | `c27b3b49b9a9eb09f72d746d07be4e7a51038ad345ffcfac6249259169b5a2d4` |
| `text.rtf` | `3e900f5951ed9d0d645465dce2892795d0a3f8fdaecdfad0e1ecba5daa50f5cf` |
| `text.doc` | `72ed22966ac5862f90ec8466140aa83eddf28f0b249e83863a546487e39a2657` |
| `deck.ppt` | `820b971dea593b1df3df9cc51c615642c3b811b748cca4e7315adef389bde354` |
| `deck.pptx` | `aefaf77242df36eb3164b0361c9adc9b82372882c24d76b997c053adb512274c` |
