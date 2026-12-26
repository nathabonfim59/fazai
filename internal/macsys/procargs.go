// Package macsys holds the macOS process facts that golang.org/x/sys has no portable call for.
package macsys

import (
	"bytes"
	"encoding/binary"
)

// hasEnv looks for kv in the reply of kern.procargs2: the number of arguments as an int, the
// program's path, zeros, the arguments and then the environment, each ended by a zero.
func hasEnv(b []byte, kv string) bool {
	if len(b) < 4 || kv == "" {
		return false
	}
	args := int(int32(binary.LittleEndian.Uint32(b)))
	path := bytes.IndexByte(b[4:], 0)
	if args < 0 || path < 0 {
		return false
	}
	rest := bytes.TrimLeft(b[4+path:], "\x00")
	for i := 0; len(rest) > 0; i++ {
		s, after, _ := bytes.Cut(rest, []byte{0})
		// An argument that reads like the variable is not the variable.
		if i >= args && string(s) == kv {
			return true
		}
		rest = after
	}
	return false
}
