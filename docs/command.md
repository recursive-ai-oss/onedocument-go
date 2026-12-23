# The onedocument command

`onedocument` does from a terminal or a script what the library does from Go.

```
go install recursiveai.org/go/onedocument/cmd/onedocument@latest
onedocument help
onedocument help render
```

A file's format is told from its content, not its name. Options may stand before
or after the file names, and `--` ends them, for a name that starts with `-`.

## Commands

| Command | Does | Example |
|---|---|---|
| `detect` | names the format of each file | `onedocument detect upload.bin` |
| `extract` | writes the text of files | `onedocument extract -o notes.txt notes.docx` |
| `inspect` | lists hidden and personal content and the names a file records | `onedocument inspect -json contract.docx` |
| `convert` | writes a file in another format | `onedocument convert old.doc new.docx` |
| `render` | draws pages as PDF, SVG, PNG, JPEG, TIFF or WebP | `onedocument render -pages 1-3 -o page.png report.docx` |
| `template` | fills a DOCX, XLSX or PPTX template with JSON or XML | `onedocument template -o invoice.docx invoice-template.docx order.json` |
| `recalc` | calculates a workbook's formulas | `onedocument recalc -o result.xlsx model.xlsx` |
| `sanitize` | removes hidden and personal content | `onedocument sanitize -o clean.docx draft.docx` |
| `redact` | removes text so that it cannot be recovered | `onedocument redact -text-file names.txt -o public.docx internal.docx` |
| `check` | checks accessibility | `onedocument check slides.pptx` |
| `sign` | adds a digital signature | `onedocument sign -key me.key -cert me.crt -o signed.docx report.docx` |
| `verify` | verifies digital signatures | `onedocument verify -root ca.crt -crl ca.crl signed.docx` |

`onedocument version` prints the version.

## Exit status

| Status | Meaning |
|---|---|
| 0 | done; warnings may be on standard error |
| 1 | failed: an input cannot be read or processed, or an output cannot be written |
| 2 | the command line is wrong; nothing was done |
| 3 | a problem was found: `template -check` found errors, `check` found errors (with `-strict`, warnings too), or `verify` did not find every signature good |
| 4 | a redaction or sanitising could not be verified; nothing was written |

Messages go to standard error. When the reader of a pipe stops, the command ends
as other commands do, without a message.

## Files

- An existing file is not replaced without `-force`.
- An output that is one of the files read is refused, also with `-force`.
  `recalc`, `sanitize` and `sign` rewrite their input with `-in-place`.
- Outputs are written under another name beside their place and renamed into it
  when all are complete. A command that fails leaves no new or half-written
  file.
- An option that cannot be honoured, such as `-dpi` for a PDF, is an error.
- `-` as an input is standard input, and `-o -` is standard output. `convert`
  and `render` then need `-to` to name the format.
- `-json` prints a JSON value with fixed field names, where a command has
  something to report.

## Passwords and keys

For an encrypted input, `convert`, `render`, `extract`, `inspect`, `template`,
`recalc`, `sanitize`, `redact` and `check` take the password one of four ways:
`-password-env NAME`, `-password-file FILE`, `-password-stdin`, or `-password`,
which other users of the machine can see.

`recalc` answers no function that needs a service: those cells keep their stored
values, and each is named in a warning.

What is saved from an encrypted file stays encrypted with the same password:
`convert` to a document, workbook or presentation, `recalc` (in place too) and
`template`. A format that cannot be encrypted, such as CSV, HTML or Markdown, is
refused. `-decrypt` writes without encryption. PDF files, pictures and extracted
text are new outputs and are not encrypted. `sanitize` and `redact` write their
result without encryption, with a warning from `sanitize`, and never rewrite an
encrypted file in place.

`sign` reads an unencrypted PEM private key from `-key FILE`, from standard
input with `-key -`, or from the environment with `-key-env NAME`.

## Notes

- `render` takes the fonts installed on the machine unless `-font-dir` names
  others, so the same file can be drawn differently on another machine. An image
  or SVG holds one page: the first, or those of `-pages`, written as
  `name-N.ext` when there are several. When none of the `-font-dir` directories
  exists, the installed fonts are used, with a warning. A PDF/UA file needs a
  title: without `-title` or one in the file, the file's name is used.
- `sanitize` and `redact` write Office Open XML, whatever the input was.
  `sanitize` reports, and leaves, what it never removes (embedded objects,
  ActiveX controls, linked content, pivot caches and the data model). If
  anything it was to remove is kept, is found again elsewhere, or cannot be
  searched for, it writes nothing; `-keep` leaves a category alone.
- `verify` trusts no certificate unless `-root` names it, and fetches nothing:
  give revocation lists with `-crl`.
- A name read from a file is printed with its control characters replaced, and
  so is extracted text when it goes to a terminal.
