Values recorded from desktop Excel 16.0.20527 (US English settings): each file
lists a format code, a value and the text Excel displayed.

| File | Columns | SHA-256 |
|---|---|---|
| excel-grid.tsv | id, code, kind (n number, t text), value, TEXT() result, cell display | 1a015e88c830ed79fbcc65fd1f9d0dc0b081a4f9800c31acbfc3dafb2d9e4252 |
| excel-locales.tsv | code, value, cell display | d7f29efc6ee27ccdd936c350fa6d503c097a0f71c6aa0bb09da5b1c7cfb5b2b1 |
| excel-numerals.tsv (Excel 16.0.20625) | locale tag, DBNum, number, TEXT() result under General | 10dde88957b7672dbe07898081ce819b77a241c8824b3b5ee5b7372d59695bff |
| excel-hijri.tsv (Excel 16.0.20625) | serial, TEXT() result under B2yyyy/mm/dd | fb03545787a4d2e68ea042145e4dee7e81218cb6c9b42b11c42551fe71c15eb8 |

A backslash is written twice. In the grid, `<none>` marks a code Excel refused to store in a cell, and a cell
display made only of `#` is a value that did not fit its column or could not
be shown.
