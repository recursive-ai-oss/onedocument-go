package biff

import (
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/ole/propset"
)

// properties writes the document properties as the summary streams
// ([MS-OSHARED] 2.3.3).
func (e *exporter) properties() ([]cfbio.Item, error) {
	p, err := e.wb.Properties()
	if err != nil {
		e.lose("xls.properties", "", "", "the document properties cannot be read and are not written")
		return nil, nil
	}
	summary, document, err := propset.MarshalDocumentProperties(p)
	if err != nil {
		e.lose("xls.properties", "", "", "a document property cannot be written: "+err.Error())
	}
	var items []cfbio.Item
	if len(summary) > 0 {
		items = append(items, cfbio.Bytes(propset.SummaryStreamName, summary))
	}
	if len(document) > 0 {
		items = append(items, cfbio.Bytes(propset.DocumentSummaryStreamName, document))
	}
	return items, nil
}
