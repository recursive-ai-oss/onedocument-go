package officecrypt

import (
	"encoding/hex"
	"testing"
)

func unhex(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The encryption header of a presentation that PowerPoint saved with the
// password "hello" (attached to LibreOffice bug 33538), and the first eight
// bytes of its EncryptedSummary stream: the offset and size of the descriptor
// table, 816 and 132, which are encrypted too.
func TestPowerPointVector(t *testing.T) {
	header := unhex(t, "0200020004000000760000000400000000000000016800000480000028000000010000003000c801000000004d006900630072006f0073006f0066007400200042006100730065002000430072007900700074006f0067007200610070006800690063002000500072006f00760069006400650072002000760031002e003000000010000000f6726d94e45f60d10be156898925b9e09f1820becc60e92cd1cef3662e63594114000000fcf938c2ce4992b3c2202d84ea1123b46ff0185a")
	c, err := OpenHeader(header, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if info := c.Info(); info.Scheme != CryptoAPI || info.KeyBits != 40 || !info.PropertiesEncrypted {
		t.Errorf("%+v", info)
	}
	head := unhex(t, "73297429a3db076f")
	c.crypt(0, head)
	if le.Uint32(head) != 816 || le.Uint32(head[4:]) != 132 {
		t.Errorf("summary header %x", head)
	}
}

// The worked values of [MS-OFFCRYPTO] and the value Excel stores for
// "password".
func TestPasswordVerifiers(t *testing.T) {
	if got := SpreadsheetPasswordHash("password"); got != 0x83AF {
		t.Errorf("16-bit verifier %04X", got)
	}
	if got := DocumentPasswordKey("Example"); got != 0x64CEED7E {
		t.Errorf("32-bit key %08X", got)
	}
	if got := DocumentPasswordKey(""); got != 0 {
		t.Errorf("32-bit key of nothing %08X", got)
	}
	if got := string(ansi("a€éΩ sixteen letters")); got != "a\x80\xe9? sixteen le" {
		t.Errorf("code page %q", got)
	}
}
