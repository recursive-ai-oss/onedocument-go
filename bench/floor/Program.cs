// Usage: floor <inputs> <row>...
// Does each row's job on the files "go test -run TestWriteInputs" left in
// <inputs>, checks the result, and prints a line in the format of Go's
// benchmarks, so that both sides can be read by the same tools. With
// FLOOR_CHECK set it only does each job and checks it.
using System.Diagnostics;
using System.Globalization;
using RecursiveAI.OneDocument;
using RecursiveAI.OneDocument.Presentations;
using RecursiveAI.OneDocument.Spreadsheets;
using RecursiveAI.OneDocument.Spreadsheets.Streaming;

string dir = args[0];
string At(string name) => Path.Combine(dir, name);
const int CalcRows = 5000, EditRows = 20000;
var clock = new Stopwatch();
long setup = 0;

foreach (string row in args[1..])
{
    Action job = Job(row);
    job();
    if (Environment.GetEnvironmentVariable("FLOOR_CHECK") is not null)
    {
        Console.WriteLine($"ok {row}");
        continue;
    }
    var warm = Stopwatch.StartNew();
    for (int i = 0; i < 20 && warm.Elapsed.TotalSeconds < 2; i++) job();
    GC.Collect();
    long before = GC.GetTotalAllocatedBytes(true);
    setup = 0;
    var total = Stopwatch.StartNew();
    clock.Restart();
    int n = 0;
    do { job(); n++; } while (total.Elapsed.TotalSeconds < 1);
    clock.Stop();
    double ns = clock.Elapsed.TotalNanoseconds / n;
    long bytes = (GC.GetTotalAllocatedBytes(true) - before - setup) / n;
    Console.WriteLine(string.Create(CultureInfo.InvariantCulture, $"Benchmark{row}/dotnet \t{n}\t{ns:F0} ns/op\t{bytes} B/op"));
}

static void Check(bool ok, string what)
{
    if (!ok) throw new InvalidOperationException(what);
}

Action Job(string row)
{
    switch (row)
    {
        case "RecalcCold":
        {
            byte[] data = File.ReadAllBytes(At("calc.xlsx"));
            return () =>
            {
                // Opening is outside what is measured.
                clock.Stop();
                long start = GC.GetTotalAllocatedBytes(true);
                using var book = Workbook.Open(new MemoryStream(data));
                Worksheet sheet = book.Sheets["Calc"];
                _ = sheet["A1"].Number;
                _ = book.Sheets["Table"]["A1"].Number;
                setup += GC.GetTotalAllocatedBytes(true) - start;
                clock.Start();
                book.Recalculate();
                Totals(sheet, 1, 1);
            };
        }
        case "RecalcIncremental":
        {
            var book = Workbook.Open(new MemoryStream(File.ReadAllBytes(At("calc.xlsx"))));
            book.Recalculate();
            Worksheet sheet = book.Sheets["Calc"];
            int turn = 0, k = CalcRows / 2;
            return () =>
            {
                int a = 7 + 2 * (++turn % 2);
                sheet[k, 1].Value = a;
                book.Recalculate();
                Totals(sheet, k, a);
            };
        }
        case "XLSBRead":
        {
            byte[] data = File.ReadAllBytes(At("values.xlsb"));
            return () => Check(ReadXlsb(data) == ValueSum(), "XLSB values");
        }
        case "XLSBEdit":
        {
            byte[] data = File.ReadAllBytes(At("values.xlsb"));
            var output = new MemoryStream();
            bool checkedOnce = false;
            return () =>
            {
                using var book = Workbook.Open(new MemoryStream(data));
                book.Sheets["Data"]["B2"].Value = 1234.5;
                output.SetLength(0);
                book.SaveAs(output, OfficeFormat.Xlsb);
                if (!checkedOnce)
                {
                    Check(ReadXlsb(output.ToArray()) == ValueSum() + 1234.25, "edited XLSB values");
                    checkedOnce = true;
                }
            };
        }
        case "PPTXEdit":
        {
            byte[] data = File.ReadAllBytes(At("deck.pptx"));
            var output = new MemoryStream();
            return () =>
            {
                using var deck = Presentation.Open(new MemoryStream(data));
                deck.Slides[0].Shapes[0].TextBody!.SetText("Edited title");
                output.SetLength(0);
                deck.SaveAs(output, OfficeFormat.Pptx);
                Check(output.Length > data.Length / 2, "PPTX output");
            };
        }
        case "ODSRead": return Convert("sheet.ods", "xlsx");
        case "ODTRead": return Convert("text.odt", "docx");
        case "RTFRead": return Convert("text.rtf", "docx");
        case "DOCRead": return Convert("text.doc", "docx");
        case "PPTRead": return Convert("deck.ppt", "pptx");
        case "PDFDOCX": return Convert("report.docx", "pdf");
        case "PDFXLSX": return Convert("report.xlsx", "pdf");
        case "PDFPPTX": return Convert("deck.pptx", "pdf");
        case "TextDOCX": return Text("report.docx", "marker-1999");
        case "TextXLSX": return Text("report.xlsx", "sku-0000999");
        case "TextPPTX": return Text("deck.pptx", "marker-99");
    }
    throw new ArgumentException(row);
}

Action Convert(string input, string extension)
{
    string output = At("floor-" + Path.GetFileNameWithoutExtension(input) + "." + extension);
    return () =>
    {
        File.Delete(output);
        Office.Convert(At(input), output);
        Check(new FileInfo(output).Length > 10_000, "output of " + input);
    };
}

Action Text(string input, string marker) =>
    () => Check(Office.ExtractText(At(input)).Contains(marker, StringComparison.Ordinal), "text of " + input);

// The sum of the numbers of the value sheet, without its column of dates.
static double ValueSum()
{
    double sum = 0;
    for (int i = 0; i < EditRows; i++)
        sum += i + i * 0.25 + i * 7919 % 100000 / 100.0 + i % 97 + i % 1000 / 8.0;
    return sum;
}

static double ReadXlsb(byte[] data)
{
    using XlsbStreamReader book = XlsbStreamReader.Open(new MemoryStream(data));
    using var sheet = book.OpenSheet(0);
    double sum = 0;
    long text = 0;
    while (sheet.ReadRow())
    {
        while (sheet.ReadCell())
        {
            if (sheet.Kind == CellValueKind.Number && sheet.Address.ToString()[0] != 'G') sum += sheet.Number;
            else if (sheet.Kind == CellValueKind.Text) text += sheet.TextUtf8.Length;
        }
    }
    Check(text > 0, "XLSB text");
    return sum;
}

static void Totals(Worksheet sheet, int k, int a)
{
    double h1 = 0, h2 = 0;
    for (int i = 1; i <= CalcRows; i++)
    {
        double c = (i == k ? a : i) * (double)((i - 1) % 100 + 1);
        h1 += c;
        if (c > 1000) h2 += c;
    }
    Check(Math.Abs(sheet["H1"].Number - h1) < 1e-6 * h1, "H1");
    Check(Math.Abs(sheet["H2"].Number - h2) < 1e-6 * h2, "H2");
}
