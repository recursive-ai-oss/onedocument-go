package wordfield

import "strings"

// Splice adds the result of a nested field to the instruction that is being put
// together in code. A result stays one argument: outside quotes it is quoted
// where it has to be. In a formula it is part of the expression as it stands.
func Splice(code *strings.Builder, value string) {
	soFar := code.String()
	if strings.HasPrefix(strings.TrimSpace(soFar), "=") {
		code.WriteString(value)
		return
	}
	inside := false
	for i := 0; i < len(soFar); i++ {
		switch soFar[i] {
		case '\\':
			if inside {
				i++
			}
		case '"':
			inside = !inside
		}
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value)
	switch {
	case inside:
		code.WriteString(escaped)
	case value == "" || strings.ContainsAny(value, " \t\r\n\u00a0\"\\"):
		code.WriteString(`"` + escaped + `"`)
	default:
		code.WriteString(value)
	}
}
