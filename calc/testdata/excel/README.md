Values recorded from desktop Excel 16.0.20527 (en-US).

The formulas were written by us, mostly generated as cross products of typical,
boundary and erroneous arguments. Desktop Excel entered each one and
recalculated; the files hold what it answered.

Each line of a `.tsv` file is, separated by tabs:

1. an identifier;
2. how the formula was entered: `a1` or `r1c1`;
3. the formula;
4. the formula as Excel read it back in A1 notation, when recorded;
5. the same in R1C1 notation, when recorded;
6. the answer: `n:` number, `s:` text, `b:` logical or `e:` error (Excel's
   error number), prefixed with `ROWSxCOLUMNS|` for a block, whose values are
   separated by the byte 0x1F; `rejected` when Excel refused the formula,
   or nothing when no answer was recorded.

Where columns 4 and 5 are filled, formula number i (from 0) of the file sat in
cell B(60i+1), and formulas read the answers of the others. `database.cells`
lists the cells the `database.tsv` formulas read.

`function-prefixes.tsv` lists function names with the prefix Excel stored each
under.
