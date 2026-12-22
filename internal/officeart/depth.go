package officeart

// TooDeep reports whether the drawing holds groups nested further than
// [Shapes] walks, so that some shapes are not in its answer.
func TooDeep(b []byte) bool {
	type level struct {
		b     []byte
		depth int
	}
	stack := []level{{b, 0}}
	for len(stack) > 0 {
		l := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for r := range Records(l.b) {
			if r.Type != SpgrContainer {
				continue
			}
			if l.depth >= maxGroupDepth {
				return true
			}
			stack = append(stack, level{r.Data, l.depth + 1})
		}
	}
	return false
}
