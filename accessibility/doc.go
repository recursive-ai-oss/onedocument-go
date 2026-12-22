// Package accessibility checks Word documents, workbooks and presentations
// against the rules of the Office Accessibility Checker, and applies the fixes
// that can be made safely.
//
// [CheckDocument], [CheckWorkbook] and [CheckPresentation] read a file and
// change nothing. Each [Finding] names its [Rule], says where it is and offers
// the fixes that [Finding.Apply] can make on the object that was checked;
// saving that object writes them, and leaves every other part as it was. A fix
// that needs a person's words takes them from the caller: nothing is invented.
//
// The rules and severities are those Microsoft publishes under "Rules for the
// Accessibility Checker", with a few checks that Office's guidance asks for.
// Where Microsoft states no threshold, the choice is documented with the rule.
// A check that cannot be made, such as contrast against a picture, is listed in
// [Report.Skipped] rather than passed.
package accessibility
