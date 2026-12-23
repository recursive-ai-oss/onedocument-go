module recursiveai.org/go/onedocument

go 1.24

require (
	recursiveai.org/go/onearchive v0.0.0-20261223150819-daf9f48e7177
	recursiveai.org/go/onefont v1.2.0
	recursiveai.org/go/onehtml v1.6.1
	recursiveai.org/go/oneimage v1.1.0
	recursiveai.org/go/onepdf v1.0.1 // indirect
	recursiveai.org/go/onerender v1.5.1
)

// Not yet published under its own path.
replace recursiveai.org/go/onearchive => github.com/recursive-ai-oss/onearchive-go v0.0.0-20261223150819-daf9f48e7177

require recursiveai.org/go/onecrypto v0.0.0-20261223103535-389669ba6d45

replace recursiveai.org/go/onecrypto => github.com/recursive-ai-oss/onecrypto-go v0.0.0-20261223103535-389669ba6d45
