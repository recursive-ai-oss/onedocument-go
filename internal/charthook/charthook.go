// Package charthook carries what package chart offers to the other packages of
// this module only. Package chart fills the variables in when it is
// initialised, so that a caller asserts them to the function they hold.
package charthook

// Cells is a func(func(v *chart.Values, text bool) error) chart.Option that
// gives an editor the cells of a workbook, and Embedded a
// func(chart.Spec, ...chart.Option) (part, workbook []byte, err error) that
// writes a chart with the workbook to embed beside it.
var Cells, Embedded any
