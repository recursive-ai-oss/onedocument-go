# Third-party notices

onedocument's own code is licensed `MIT OR Apache-2.0`. The material below is
redistributed with it under its own terms.

## ECMA-376, 5th edition: XML schemas

`internal/schemagen/xsd/transitional`, `.../strict` and `.../opc` hold the XML
Schemas of ECMA-376 Parts 4, 1 and 2, unchanged. The packages below `schema/`
are generated from them and implement the functionality they specify.
Source: <https://ecma-international.org/publications-and-standards/standards/ecma-376/>

> COPYRIGHT NOTICE
>
> © Ecma International
>
> By obtaining and/or copying this work, you (the licensee) agree that you have
> read, understood, and will comply with the following terms and conditions.
>
> This document may be copied, published and distributed to others, and certain
> derivative works of it may be prepared, copied, published, and distributed, in
> whole or in part, provided that the above copyright notice and this Copyright
> License and Disclaimer are included on all such copies and derivative works.
> The only derivative works that are permissible under this Copyright License
> and Disclaimer are:
>
> (i) works which incorporate all or portion of this document for the purpose of
> providing commentary or explanation (such as an annotated version of the
> document),
>
> (ii) works which incorporate all or portion of this document for the purpose of
> incorporating features that provide accessibility,
>
> (iii) translations of this document into languages other than English and into
> different formats and
>
> (iv) works by making use of this specification in standard conformant products
> by implementing (e.g. by copy and paste wholly or partly) the functionality
> therein.
>
> However, the content of this document itself may not be modified in any way,
> including by removing the copyright notice or references to Ecma
> International, except as required to translate it into languages other than
> English or into a different format.
>
> The official version of an Ecma International document is the English language
> version on the Ecma International website. In the event of discrepancies
> between a translated version and the official version, the official version
> shall govern.
>
> The limited permissions granted above are perpetual and will not be revoked by
> Ecma International or its successors or assigns.
>
> This document and the information contained herein is provided on an "AS IS"
> basis and ECMA INTERNATIONAL DISCLAIMS ALL WARRANTIES, EXPRESS OR IMPLIED,
> INCLUDING BUT NOT LIMITED TO ANY WARRANTY THAT THE USE OF THE INFORMATION
> HEREIN WILL NOT INFRINGE ANY OWNERSHIP RIGHTS OR ANY IMPLIED WARRANTIES OF
> MERCHANTABILITY OR FITNESS FOR A PARTICULAR PURPOSE.

## Microsoft Open Specifications: extension schemas

`internal/schemagen/xsd/microsoft` holds the XML Schemas printed in [MS-DOCX],
[MS-XLSX], [MS-PPTX], [MS-ODRAWXML] and [MS-OFFMACRO2], in the revisions named
in `internal/schemagen/pins.txt`. They are copyright Microsoft Corporation. One
change was made: in one [MS-OFFMACRO2] schema, the missing `>` that closes the
root start tag was added.

> Copyrights. This documentation is covered by Microsoft copyrights. Regardless
> of any other terms that are contained in the terms of use for the Microsoft
> website that hosts this documentation, you can make copies of it in order to
> develop implementations of the technologies that are described in this
> documentation and can distribute portions of it in your implementations that
> use these technologies or in your documentation as necessary to properly
> document the implementation. You can also distribute in your implementation,
> with or without modification, any schemas, IDLs, or code samples that are
> included in the documentation. This permission also applies to any documents
> that are referenced in the Open Specifications documentation.
