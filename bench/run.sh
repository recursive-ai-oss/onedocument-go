#!/bin/sh
# Runs the rows, this library and the others in turn, round after round, so
# that a change in the load of the machine touches both alike.
#
#   ./run.sh [rounds]        results in out/results.txt
#
# ROWS names the rows to run (default: all). BENCHTIME is passed to
# -benchtime. BENCH_FONTS is the folder of fonts the PDF rows render with.
# The rows without a competitor in Go also run in .NET, if dotnet is found.
set -eu
cd "$(dirname "$0")"
rounds=${1:-3}
rows=${ROWS:-"XLSXStreamRead XLSXStreamWrite XLSXEdit XLSRead RecalcCold RecalcIncremental
  DOCXEdit DOCXTemplate MarkdownImport PPTXEdit XLSBRead XLSBEdit ODSRead ODTRead RTFRead
  DOCRead PPTRead TextDOCX TextXLSX TextPPTX PDFDOCX PDFXLSX PDFPPTX"}
floor_rows=" RecalcCold RecalcIncremental PPTXEdit XLSBRead XLSBEdit ODSRead ODTRead RTFRead
  DOCRead PPTRead TextDOCX TextXLSX TextPPTX PDFDOCX PDFXLSX PDFPPTX "
floor_rows=$(echo $floor_rows)
mkdir -p out/inputs
go test -c -o out/bench.test .
BENCH_INPUTS=$PWD/out/inputs out/bench.test -test.run '^TestWriteInputs$'
dotnet=
if command -v dotnet >/dev/null; then
	dotnet build -c Release -o out/floor floor >out/floor-build.log
	dotnet=yes
fi
: >out/results.txt
i=0
while [ $i -lt $rounds ]; do
	i=$((i + 1))
	for row in $rows; do
		out/bench.test -test.run '^$' -test.bench "^Benchmark$row\$" -test.benchmem \
			-test.benchtime "${BENCHTIME:-1s}" >>out/results.txt 2>&1 || echo "FAIL $row" >>out/results.txt
		case " $floor_rows " in
		*" $row "*)
			[ -z "$dotnet" ] ||
				dotnet out/floor/floor.dll out/inputs $row >>out/results.txt 2>&1 || echo "FAIL $row dotnet" >>out/results.txt
			;;
		esac
	done
	echo "round $i done"
done
