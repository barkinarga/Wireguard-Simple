package app

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
)

// Linux and the WireGuard apps limit interface names to 15 characters.
const maxTunnelName = 15

var latin = strings.NewReplacer(pairs(
	"aàáâãäåāăąæ", "cçćčĉċ", "dďđð", "eèéêëēĕėęě", "gğĝġģ", "hĥħ", "iìíîïĩīĭįı", "jĵ", "kķ", "lĺļľł",
	"nñńņňŋ", "oòóôõöøōŏőœ", "rŕŗř", "sśŝşšșß", "tţťŧțþ", "uùúûüũūŭůűų", "wŵ", "yýÿŷ", "zźżž",
)...)

func pairs(groups ...string) (out []string) {
	for _, group := range groups {
		letters := []rune(group)
		for _, r := range letters[1:] {
			out = append(out, string(r), string(letters[0]))
			if upper := unicode.ToUpper(r); upper != r {
				out = append(out, string(upper), strings.ToUpper(string(letters[0])))
			}
		}
	}
	return append(out, "İ", "I", "ẞ", "S")
}

// configFilename names an export after its client. wg-quick and the mobile apps
// take the tunnel name from the file name and refuse anything they cannot use.
func configFilename(p Peer) string {
	var b strings.Builder
	gap := false
	for _, r := range latin.Replace(p.Name) {
		switch {
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			if gap && b.Len() > 0 {
				b.WriteByte('-')
			}
			gap = false
			b.WriteRune(r)
		case !unicode.Is(unicode.Mn, r):
			gap = true
		}
	}
	name := b.String()
	digest := sha256.Sum256([]byte(p.ID))
	id := hex.EncodeToString(digest[:])
	switch {
	case name == "" || name == "lo" || name == "all" || name == "default":
		name = "wg-" + id[:8]
	case len(name) > maxTunnelName:
		// Keep clients with the same beginning distinguishable.
		name = strings.TrimRight(name[:maxTunnelName-4], "-") + "-" + id[:3]
	}
	return name + ".conf"
}
