#!/usr/bin/env python3
"""Makes the password-protected files of this directory with LibreOffice.

The two agile files are not made here: LibreOffice writes standard
encryption. agile.xlsx (password "Epp lus-1") and agile-default-password.xlsx
(Office's default password) were written with EPPlus 4.5.3.3 from generated
cells and are kept as they are.

Run with the Python that has LibreOffice's uno module. The files differ from
run to run (new salts), so SHA256SUMS is rewritten too. All passwords are
"test-password".
"""
import hashlib, os, subprocess, sys, tempfile, time
import uno
from com.sun.star.beans import PropertyValue

HERE = os.path.dirname(os.path.abspath(__file__))
PASSWORD = "test-password"


def prop(name, value):
    p = PropertyValue()
    p.Name, p.Value = name, value
    return p


def connect(pipe):
    local = uno.getComponentContext()
    resolver = local.ServiceManager.createInstanceWithContext("com.sun.star.bridge.UnoUrlResolver", local)
    for _ in range(120):
        try:
            ctx = resolver.resolve(f"uno:pipe,name={pipe};urp;StarOffice.ComponentContext")
            return ctx, ctx.ServiceManager.createInstanceWithContext("com.sun.star.frame.Desktop", ctx)
        except Exception:
            time.sleep(0.5)
    raise RuntimeError("LibreOffice did not start")


def save(doc, name, filter_name, password):
    args = [prop("FilterName", filter_name), prop("Overwrite", True)]
    if password:
        args.append(prop("Password", password))
    doc.storeToURL(uno.systemPathToFileUrl(os.path.join(HERE, name)), tuple(args))


def configure(ctx, node, name, value):
    provider = ctx.ServiceManager.createInstanceWithContext(
        "com.sun.star.configuration.ConfigurationProvider", ctx)
    update = provider.createInstanceWithArguments(
        "com.sun.star.configuration.ConfigurationUpdateAccess", (prop("nodepath", node),))
    uno.invoke(update, "setPropertyValue", (name, value))
    update.commitChanges()


def main():
    with tempfile.TemporaryDirectory() as profile:
        pipe = f"officecrypt{os.getpid()}"
        office = subprocess.Popen([
            "soffice", "--headless", "--norestore",
            f"-env:UserInstallation={uno.systemPathToFileUrl(profile)}",
            f"--accept=pipe,name={pipe};urp;"])
        try:
            ctx, desktop = connect(pipe)
            # A thumbnail would make plain.ppt fifty times larger.
            configure(ctx, "/org.openoffice.Office.Common/Save/Document", "GenerateThumbnail", False)
            new = lambda kind: desktop.loadComponentFromURL(f"private:factory/{kind}", "_blank", 0, (prop("Hidden", True),))

            doc = new("swriter")
            doc.Text.setString("Hello from an encrypted document.\n" + "The quick brown fox jumps over the lazy dog. " * 120)
            save(doc, "standard.docx", "MS Word 2007 XML", PASSWORD)
            save(doc, "rc4.doc", "MS Word 97", PASSWORD)
            save(doc, "plain.doc", "MS Word 97", "")
            # The newest ODF that LibreOffice writes derives the key with Argon2id
            # and encrypts the whole package as one entry with AES-256-GCM.
            save(doc, "argon2.odt", "writer8", PASSWORD)
            # ODF 1.2 encrypts entry by entry with AES-256-CBC and PBKDF2.
            configure(ctx, "/org.openoffice.Office.Common/Save/ODF", "DefaultVersion", uno.Any("short", 4))
            save(doc, "aes.odt", "writer8", PASSWORD)
            doc.close(True)

            doc = new("scalc")
            sheet = doc.Sheets.getByIndex(0)
            for row in range(200):
                sheet.getCellByPosition(0, row).setString(f"row {row + 1}")
                sheet.getCellByPosition(1, row).setValue(row * 1.5)
            doc.Sheets.insertNewByName("Second", 1)
            doc.Sheets.getByIndex(1).getCellByPosition(0, 0).setString("on the second sheet")
            save(doc, "standard.xlsx", "Calc MS Excel 2007 XML", PASSWORD)
            save(doc, "rc4.xls", "MS Excel 97", PASSWORD)
            save(doc, "plain.xls", "MS Excel 97", "")
            sheet.protect(PASSWORD)
            save(doc, "protected.xlsx", "Calc MS Excel 2007 XML", "")
            doc.close(True)

            doc = new("simpress")
            page = doc.DrawPages.getByIndex(0)
            box = doc.createInstance("com.sun.star.drawing.TextShape")
            page.add(box)
            box.setSize(uno.createUnoStruct("com.sun.star.awt.Size", 10000, 2000))
            box.setString("Hello from an encrypted presentation.")
            save(doc, "standard.pptx", "Impress MS PowerPoint 2007 XML", PASSWORD)
            save(doc, "plain.ppt", "MS PowerPoint 97", "")
            doc.close(True)
        finally:
            try:
                desktop.terminate()
            except Exception:
                pass
            try:
                office.wait(timeout=60)
            except subprocess.TimeoutExpired:
                office.kill()
    with open(os.path.join(HERE, "SHA256SUMS"), "w") as out:
        for name in sorted(os.listdir(HERE)):
            if name.split(".")[-1] in ("docx", "xlsx", "pptx", "doc", "xls", "ppt", "odt"):
                with open(os.path.join(HERE, name), "rb") as f:
                    out.write(f"{hashlib.sha256(f.read()).hexdigest()}  {name}\n")


if __name__ == "__main__":
    main()
