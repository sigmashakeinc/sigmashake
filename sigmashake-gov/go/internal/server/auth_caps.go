package server

var AuthCaps = []string{}

func CurrentAuthCaps() []string {
	return append([]string{}, AuthCaps...)
}
