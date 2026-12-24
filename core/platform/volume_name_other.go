//go:build !windows

package platform

import "strings"

func decodeLegacyNonUTF8(raw string) string {
	return strings.ToValidUTF8(raw, "")
}
