package pptbin

import "recursiveai.org/go/onedocument/internal/officeart"

const msosptRoundRect, msosptTriangle, msosptPictureFrame, msosptTextBox = 2, 5, 75, 202

// preset returns the preset of a shape type, or nothing.
func preset(kind int) string { return officeart.Preset(kind) }
