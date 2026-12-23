# onedocument documentation

The API reference is in the package documentation. These pages answer what it
does not.

| Page | What is in it |
|---|---|
| [Formats](formats.md) | what is read and written, and what a conversion loses |
| [Spreadsheets](spreadsheets.md) | cells, streaming, struct binding, calculation, pivot tables |
| [Documents](documents.md) | paragraphs, tables, revisions, fields, content controls |
| [Presentations](presentations.md) | slides, placeholders, text and notes |
| [Templates](templates.md) | the template language and mail merge |
| [Rendering](rendering.md) | PDF, tagged PDF, pictures and fonts |
| [Security](security.md) | untrusted files, encryption, signatures, redaction, sanitising |
| [Limits](limits.md) | what is not supported or differs from Office |
| [Command](command.md) | the `onedocument` command line tool |

## Which package

The import path of the module is `recursiveai.org/go/onedocument`.

| You have | Import |
|---|---|
| a file of any kind, and one job to do: convert, extract text, fill a template | the root package, `onedocument` |
| Excel workbooks | `spreadsheet` (with `xlsb`, `biff`, `csv`, `odf/ods` for the other formats) |
| Word documents | `document` (with `docbin`, `rtf/rtfdoc`, `odf/odt`, `html/htmldoc`, `markdown/mddoc`) |
| PowerPoint presentations | `presentation` (with `pptbin`, `odf/odp`) |

The root package links every format and the painting of pages. A program that
needs one kind of file only is smaller if it imports that package.
