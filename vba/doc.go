// Package vba reads, edits, adds and removes the VBA projects of Office files
// ([MS-OVBA]): the modules and their source, the references, the project's
// properties and its protection state. VBA is data here: nothing is compiled,
// interpreted or run, compiled code is never decoded and no password is
// cracked.
//
// Listing the modules of a file:
//
//	file, err := vba.OpenFile("report.docx")
//	if err != nil {
//		return err
//	}
//	if project := file.Project(); project != nil {
//		for _, m := range project.Modules {
//			fmt.Println(m.Name)
//		}
//	}
//
// [OpenFile] reads OOXML, XLSB, DOC, XLS and PPT files and a vbaProject.bin on
// its own; [ReadPackage], [SetPackage] and [RemoveFromPackage] work on the
// package of an open document. A written project holds source only: the
// compiled code and the signature of the one read are left out, because they
// would no longer match it, and the application compiles it again.
//
// Names and source come from a file and are whatever its author wrote; check a
// module's name before using it as a file name.
package vba
