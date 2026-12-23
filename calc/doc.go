// Package calc parses, prints and evaluates spreadsheet formulas with the
// semantics of current Excel.
//
// The package knows nothing about files or workbooks. A formula is parsed
// into a tree ([Parse]), and an [Evaluator] computes it over whatever data a
// [Resolver] supplies: a spreadsheet grid, the fields of a template, or a
// small table built by a test.
//
//	f, err := calc.Parse("=SUM(A1:A3)*2")
//	if err != nil {
//		return err
//	}
//	v, err := calc.NewEvaluator(grid).Eval(ctx, f, calc.Cell{Row: 5, Column: 1})
//
// # Formula text
//
// Text is read and written in the en-US form, which is also the form files
// store: ',' separates arguments and array columns, ';' separates array rows
// and '.' is the decimal point. Both A1 and R1C1 notation are supported.
//
// # Functions
//
// A [Registry] holds the built-in functions and any the caller adds; see
// [Function]. A function reads its arguments as [Value]s and uses the [Call]
// it is given to read references ([Call.Each], [Call.Numbers]), to build
// arrays ([Call.NewArray], [Call.Lift]) and to call lambdas ([Call.Invoke]).
//
// # Limits
//
// Formula text is untrusted input. Parsing bounds its length and nesting, and
// an evaluation bounds its work, the size of arrays, recursion and depth.
// Regular-expression patterns, which have PCRE2's syntax, are bounded too: a
// pattern that is too large, or a match that takes too long, is #VALUE!.
// Memory in use during an evaluation is in proportion to [WithMaxSteps].
//
// # Errors
//
// A formula that fails to compute, such as a division by zero, produces an
// error value ([ErrorCode]), never a Go error. Go errors report text that is
// not a formula ([ErrSyntax]), an exceeded limit ([ErrLimit]) or a cancelled
// context.
package calc
