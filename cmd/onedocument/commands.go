package main

// commands are the commands, in the order the help lists them.
var commands []*command

func init() {
	commands = []*command{
		{
			name: "detect", usage: "detect [-json] <file>...",
			summary: "tell what a file is, from its content",
			detail:  "Prints each file's name and format, told from the content and not the name.\nAn encrypted Office file is \"encrypted\". A file in no known format is a failure.",
			example: "onedocument detect upload.bin other.dat",
			setup:   detectCommand,
		},
		{
			name: "extract", usage: "extract [options] <file>...",
			summary: "write the text of files",
			detail:  "Writes the text of each file, a paragraph a line, to standard output or to -o.\nWith several files, one that fails is named and the others are still written\nto standard output; to -o, nothing is written unless all succeed.",
			example: "onedocument extract -o notes.txt notes.docx slides.pptx",
			setup:   extractCommand,
		},
		{
			name: "inspect", usage: "inspect [options] <file>",
			summary: "list hidden and personal content",
			detail:  "Lists comments, tracked changes, hidden text, properties and the like, and\nthe names the file records. Nothing is changed.",
			example: "onedocument inspect -json contract.docx",
			setup:   inspectCommand,
		},
		{
			name: "convert", usage: "convert [options] <file> <output>",
			summary: "write a file in another format",
			detail:  "The extension of the output names the format; -to names it for standard\noutput or another name. What the format cannot hold is warned about. An image or SVG holds\nthe first page only; render writes others. An encrypted file stays encrypted,\nexcept as PDF, a picture or text; -decrypt writes it in the clear.",
			example: "onedocument convert old.doc new.docx",
			setup:   convertCommand,
		},
		{
			name: "render", usage: "render [options] -o <output> <file>",
			summary: "draw pages as PDF, SVG or images",
			detail:  "The extension of the output names the format: .pdf, .svg, .png, .jpg, .tif or\n.webp. An image or SVG holds one page: the first, or those of -pages, written\nas name-N.ext when there are several. A PDF or TIFF holds every page asked for.\nWithout -font-dir the fonts installed on the machine are used.",
			example: "onedocument render -pages 1-3 -dpi 96 -o page.png report.docx",
			setup:   renderCommand,
		},
		{
			name: "template", usage: "template [options] -o <output> <template> <data>\n       onedocument template -check <template>",
			summary: "fill a document template with data",
			detail:  "Fills a DOCX, XLSX or PPTX template with JSON or XML data. Missing data\nrenders empty and is warned about. What an encrypted template makes is encrypted\nwith the same password unless -decrypt is given. -check reads the template only and exits\nwith status 3 if it has errors.",
			example: "onedocument template -o invoice.docx invoice-template.docx order.json",
			setup:   templateCommand,
		},
		{
			name: "recalc", usage: "recalc [options] (-o <output> | -in-place) <file>",
			summary: "calculate the formulas of a workbook",
			detail:  "Calculates the formulas and saves the workbook.",
			example: "onedocument recalc -full -o result.xlsx model.xlsx",
			setup:   recalcCommand,
		},
		{
			name: "sanitize", usage: "sanitize [options] (-o <output> | -in-place) <file>",
			summary: "remove hidden and personal content",
			detail:  "Removes hidden and personal content and writes Office Open XML, unencrypted.\nThe result is read again; if it cannot be verified to be free of what was to\nbe removed, nothing is written and the status is 4. -keep leaves a category.\n\nCategories: " + categoryNames(),
			example: "onedocument sanitize -keep comments -o clean.docx draft.docx",
			setup:   sanitizeCommand,
		},
		{
			name: "redact", usage: "redact [options] -o <output> <file>",
			summary: "remove text so that it cannot be recovered",
			detail:  "Removes every match of -text and -regexp, and the places -paragraphs, -cells\nand -slide name, and writes Office Open XML to another file, unencrypted. The\nresult is searched again; if it cannot be verified, nothing is written and the\nstatus is 4. Terms given as arguments can be seen by other users of the\nmachine; -text-file avoids that.",
			example: "onedocument redact -text-file names.txt -o public.docx internal.docx",
			setup:   redactCommand,
		},
		{
			name: "check", usage: "check [options] <file>",
			summary: "check accessibility",
			detail:  "Lists what makes a document hard to use with assistive technology. The status\nis 3 if there are errors; with -strict, warnings count too.",
			example: "onedocument check -strict slides.pptx",
			setup:   checkCommand,
		},
		{
			name: "sign", usage: "sign -key <key.pem> -cert <cert.pem> (-o <output> | -in-place) <file>",
			summary: "add a digital signature",
			detail:  "Signs an Office Open XML or OpenDocument file with an RSA or ECDSA key in\nunencrypted PEM form.",
			example: "onedocument sign -key me.key -cert me.crt -o signed.docx report.docx",
			setup:   signCommand,
		},
		{
			name: "verify", usage: "verify [options] <file>",
			summary: "verify digital signatures",
			detail:  "Verifies the signatures. The status is 0 only if the file is signed and every\nsignature is valid, trusted and covers the whole document; otherwise it is 3.\nNo certificate is trusted unless -root names it.",
			example: "onedocument verify -root company-ca.crt -crl company.crl signed.docx",
			setup:   verifyCommand,
		},
	}
}
