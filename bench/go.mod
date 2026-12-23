// Benchmarks against other Go libraries. A module of its own, so that none of
// them is a requirement of the library.
module recursiveai.org/go/onedocument/bench

go 1.26.0

require (
	github.com/extrame/xls v0.10.0
	github.com/gomutex/godocx v0.1.5
	github.com/lukasjarosch/go-docx v0.5.0
	github.com/tealeg/xlsx/v3 v3.3.13
	github.com/thedatashed/xlsxreader v1.2.8
	github.com/xuri/excelize/v2 v2.11.1
	github.com/yuin/goldmark v1.8.8
	recursiveai.org/go/onedocument v0.0.0
)

require (
	github.com/extrame/ole2 v0.11.0 // indirect
	github.com/frankban/quicktest v1.14.6 // indirect
	github.com/google/btree v1.0.0 // indirect
	github.com/google/go-cmp v0.5.9 // indirect
	github.com/kr/pretty v0.3.1 // indirect
	github.com/kr/text v0.2.0 // indirect
	github.com/peterbourgon/diskv/v3 v3.0.1 // indirect
	github.com/richardlehane/mscfb v1.0.9 // indirect
	github.com/richardlehane/msoleps v1.0.6 // indirect
	github.com/rogpeppe/fastuuid v1.2.0 // indirect
	github.com/rogpeppe/go-internal v1.9.0 // indirect
	github.com/shabbyrobe/xmlwriter v0.0.0-20200208144257-9fca06d00ffa // indirect
	github.com/tiendc/go-deepcopy v1.7.2 // indirect
	github.com/xuri/efp v0.0.3-0.20260924042702-217b81952dec // indirect
	github.com/xuri/nfp v0.0.2-0.20250530014748-2ddeb826f9a9 // indirect
	golang.org/x/crypto v0.58.0 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	recursiveai.org/go/onearchive v0.0.0-20261223032726-32a2f8c5004c // indirect
	recursiveai.org/go/onecrypto v0.0.0-20261223103535-389669ba6d45 // indirect
	recursiveai.org/go/onefont v1.2.0 // indirect
	recursiveai.org/go/onehtml v1.6.1 // indirect
	recursiveai.org/go/oneimage v1.1.0 // indirect
	recursiveai.org/go/onepdf v1.0.1 // indirect
	recursiveai.org/go/onerender v1.5.1 // indirect
)

replace recursiveai.org/go/onedocument => ../

// The same replacements as the library's go.mod.
replace recursiveai.org/go/onearchive => github.com/recursive-ai-oss/onearchive-go v0.0.0-20261223032726-32a2f8c5004c

replace recursiveai.org/go/onecrypto => github.com/recursive-ai-oss/onecrypto-go v0.0.0-20261223103535-389669ba6d45
