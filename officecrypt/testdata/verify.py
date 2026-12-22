#!/usr/bin/env python3
"""Opens the files that TestWrite* left in a directory with LibreOffice.

LibreOffice does not open encrypted binary presentations, so none are checked.

    OFFICECRYPT_OUT=/some/dir go test ./officecrypt -run Write
    python3 testdata/verify.py /some/dir
"""
import os, subprocess, sys, tempfile
import uno

from generate import connect, prop

EXPECT = {
    "doc": "quick brown fox", "docx": "quick brown fox",
    "xls": "on the second sheet", "xlsx": "on the second sheet",
    "pptx": "encrypted presentation",
}


def text(doc):
    if doc.supportsService("com.sun.star.text.TextDocument"):
        return doc.Text.String
    if doc.supportsService("com.sun.star.sheet.SpreadsheetDocument"):
        sheets = doc.Sheets
        return " ".join(sheets.getByIndex(i).getCellByPosition(0, 0).String for i in range(sheets.Count))
    pages = doc.DrawPages
    return " ".join(
        pages.getByIndex(i).getByIndex(j).String
        for i in range(pages.Count) for j in range(pages.getByIndex(i).Count))


def load(desktop, path, password):
    try:
        doc = desktop.loadComponentFromURL(
            uno.systemPathToFileUrl(path), "_blank", 0,
            (prop("Hidden", True), prop("Password", password)))
    except Exception:
        return None
    if doc is None:
        return None
    found = text(doc)
    doc.close(True)
    return found


def main():
    directory = os.path.abspath(sys.argv[1])
    failed = 0
    with tempfile.TemporaryDirectory() as profile:
        pipe = f"officecrypt{os.getpid()}"
        office = subprocess.Popen([
            "soffice", "--headless", "--norestore",
            f"-env:UserInstallation={uno.systemPathToFileUrl(profile)}",
            f"--accept=pipe,name={pipe};urp;"])
        try:
            _, desktop = connect(pipe)
            for name in sorted(os.listdir(directory)):
                kind = name.rsplit(".", 1)[-1]
                if kind not in EXPECT:
                    continue
                path = os.path.join(directory, name)
                password = "second-secret" if "password2" in name else "test-password"
                found = load(desktop, path, password)
                wrong = load(desktop, path, "not the password")
                ok = found is not None and EXPECT[kind] in found and (wrong is None or EXPECT[kind] not in wrong)
                failed += not ok
                print("ok  " if ok else "FAIL", name, "" if ok else repr(found and found[:80]))
        finally:
            try:
                desktop.terminate()
            except Exception:
                pass
            try:
                office.wait(timeout=60)
            except subprocess.TimeoutExpired:
                office.kill()
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
