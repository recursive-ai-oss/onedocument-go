package spreadsheet

import (
	"strconv"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// Calculation is how a workbook asks to be calculated (ECMA-376 Part 1,
// 18.2.2).
type Calculation struct {
	// Manual: the application recalculates only when told to. It does not
	// change what [Workbook.Recalculate] does.
	Manual bool
	// Iterative allows circular references, which are then computed again and
	// again: at most IterateCount times (0 means 100), until no value changes
	// by more than MaxChange (0 means 0.001).
	Iterative    bool
	IterateCount int
	MaxChange    float64
	// PrecisionAsDisplayed makes formulas see and give numbers as the number
	// formats of their cells show them.
	PrecisionAsDisplayed bool
}

const (
	defaultIterations = 100
	defaultMaxChange  = 0.001
	maxIterations     = 32767
)

// Calculation returns the workbook's calculation settings.
func (w *Workbook) Calculation() Calculation {
	pr := w.book.root().Child(nsMain, "calcPr")
	c := Calculation{
		Manual:               attr(pr, "calcMode") == "manual",
		Iterative:            attrBool(pr, "iterate", false),
		IterateCount:         min(attrInt(pr, "iterateCount", defaultIterations), maxIterations),
		MaxChange:            attrFloat(pr, "iterateDelta", defaultMaxChange),
		PrecisionAsDisplayed: !attrBool(pr, "fullPrecision", true),
	}
	return c
}

// SetCalculation changes the calculation settings.
func (w *Workbook) SetCalculation(c Calculation) error {
	if c.IterateCount < 0 || c.IterateCount > maxIterations || !(c.MaxChange >= 0) {
		return invalid("xlsx.calculation", "iterations are 1 to 32767 and the maximum change is not negative")
	}
	if c.IterateCount == 0 {
		c.IterateCount = defaultIterations
	}
	if c.MaxChange == 0 {
		c.MaxChange = defaultMaxChange
	}
	pr, err := w.calcPr()
	if err != nil {
		return err
	}
	switch {
	case c.Manual:
		setAttr(pr, "calcMode", "manual")
	case attr(pr, "calcMode") == "manual":
		setAttr(pr, "calcMode", "")
	}
	flag := func(name string, on bool, value string) {
		if !on {
			value = ""
		}
		setAttr(pr, name, value)
	}
	flag("iterate", c.Iterative, "1")
	flag("iterateCount", c.IterateCount != defaultIterations, strconv.Itoa(c.IterateCount))
	flag("iterateDelta", c.MaxChange != defaultMaxChange, strconv.FormatFloat(c.MaxChange, 'G', -1, 64))
	flag("fullPrecision", c.PrecisionAsDisplayed, "0")
	w.book.touch()
	w.stale()
	return nil
}

func (w *Workbook) calcPr() (node markup.Node, err error) {
	node, err = ensure(w.book.root(), workbookOrder, "calcPr")
	if err != nil {
		err = diag.NewError(diag.ErrFormat, "xlsx.calculation", diag.Location{Part: w.book.part.Name()},
			"the calculation settings cannot be written")
	}
	return node, err
}

// NeedsRecalculation reports that the file asks for every formula to be
// computed: stored values may be out of date. [Workbook.Recalculate] answers
// it, and so does the application that opens the file.
func (w *Workbook) NeedsRecalculation() bool {
	return attrBool(w.book.root().Child(nsMain, "calcPr"), "fullCalcOnLoad", false)
}

// MarkForRecalculation asks for every formula to be computed, by the
// application that opens the file and by the next [Workbook.Recalculate].
func (w *Workbook) MarkForRecalculation() error {
	pr, err := w.calcPr()
	if err != nil {
		return err
	}
	setAttr(pr, "fullCalcOnLoad", "1")
	w.book.touch()
	if w.calc != nil {
		w.calc.reset = true
	}
	return nil
}

func (w *Workbook) clearRecalculationMark() {
	if !w.NeedsRecalculation() {
		return
	}
	setAttr(w.book.root().Child(nsMain, "calcPr"), "fullCalcOnLoad", "")
	w.recalcMarked = false
	w.book.touch()
}
