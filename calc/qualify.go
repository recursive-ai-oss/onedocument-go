package calc

// Qualify returns f with every structured reference that names no table, such
// as [@Price] or [Price], naming table. A formula written in a table is stored
// that way: Excel loads a stored reference without the table's name as #REF!.
// It returns f itself when nothing changes.
func (f *Formula) Qualify(table string) *Formula {
	return f.with(func(n Node) Node {
		if t, ok := n.(*TableNode); ok && t.Table == "" {
			out := *t
			out.Table = table
			return &out
		}
		return n
	})
}
