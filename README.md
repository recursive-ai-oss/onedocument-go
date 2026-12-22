# onedocument

A pure-Go library for Word, Excel and PowerPoint documents. It is at an early
stage: the package container, the XML layer and format detection are in place.

| Package | What it does |
|---|---|
| `opc` | Open Packaging Conventions packages, zip and Flat OPC, rewritten without disturbing what was not changed |
| `markup` | Lossless XML editing, streaming reading and writing, Markup Compatibility |
| `format` | Tells what a file is from its content |
| `document` | Word-processing documents: read, edit, create and write, with resolved formatting, lists, tables, sections and text extraction |
| `diag` | Error categories, located defects, loss reports and resource limits |
| `drawing` | DrawingML themes, colours, shape properties and text, read, edited and resolved |
| `docprops` | Core, extended and custom document properties |

The module depends on the standard library only. Not affiliated with Microsoft.

Licensed under either of the Apache License 2.0 or the MIT licence, at your
option.
