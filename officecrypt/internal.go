package officecrypt

import (
	"io"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/binarycrypt"
)

func init() {
	binarycrypt.ParseFilePass = func(record []byte, password string) (binarycrypt.RecordCipher, error) {
		return parseFilePass(record, password)
	}
	binarycrypt.NewFilePass = func(password string, opts any) ([]byte, binarycrypt.RecordCipher, error) {
		o, _ := opts.([]Option)
		return newFilePass(password, o...)
	}
	binarycrypt.ODFSettings = func(opts any) (diag.Limits, io.Reader, int, uint8) {
		o, _ := opts.([]Option)
		c := newConfig(o)
		return c.lim, c.random, c.spin, uint8(c.odfCipher)
	}
}

// PropertiesEncrypted implements [binarycrypt.PropertiesCipher].
func (c *rc4Cipher) PropertiesEncrypted() bool { return c.info.PropertiesEncrypted }
