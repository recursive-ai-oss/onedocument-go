package presentation

import "recursiveai.org/go/onedocument/internal/bridge"

func init() {
	bridge.PresentationOrigin = func(p any) *any { return &p.(*Presentation).origin }
}
