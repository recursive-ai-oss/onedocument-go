package main

import "strings"

// initialisms maps a part of a name, in small letters, to how Go writes it.
// The schemas run some words together, such as idref; those are listed whole.
var initialisms = func() map[string]string {
	m := map[string]string{}
	for _, s := range strings.Fields("ANSI ASCII CLSID CSS DDE DLL DPI GUID HSL HTML ID IME ISO KPI LCID LTR " +
		"OLAP OLE OLEDB PNG RGB RSID RTF RTL SQL SRGB SVG UI UID URI URL USB UTC VML XML XMLID XSLT") {
		m[strings.ToLower(s)] = s
	}
	for _, s := range strings.Fields("IDs KPIs RSIDs URLs AddlXML DxfID EquationXML FmtID IDCntr IDDest IDMap IDRef " +
		"IDSrc NamespaceURI NsID OLEID ParIDs ProvID RegroupID RelID ScRGB ShapeID SigProvURL SpID SpIDMax") {
		m[strings.ToLower(s)] = s
	}
	return m
}()
