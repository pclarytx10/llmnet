package modelid

// PlainPath reports whether p is short and made only of the characters that
// ordinary model files use. A file name is chosen by whoever published the
// model, so one that isn't plain is never repeated to an agent: it could be a
// sentence written for the agent to read.
func PlainPath(p string) bool {
	if p == "" || len(p) > 200 {
		return false
	}
	for _, c := range p {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '-', c == '_', c == '/', c == '+', c == '(', c == ')':
		default:
			return false
		}
	}
	return true
}

// PlainPaths reports whether every file's path is plain.
func PlainPaths(files []File) bool {
	for _, f := range files {
		if !PlainPath(f.Path) {
			return false
		}
	}
	return true
}
