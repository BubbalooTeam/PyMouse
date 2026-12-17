package update

import (
	"context"
	"html"
	"os/exec"
	"strings"
	"unicode/utf16"
)

func runCommand(ctx context.Context, workdir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = workdir
	output, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(output)), err
}

func problemText(result string) string {
	const maxUnits = 3500
	if len(utf16.Encode([]rune(result))) > maxUnits {
		runes := []rune(result)
		start, units := len(runes), 0
		for start > 0 {
			runeUnits := 1
			if runes[start-1] > 0xFFFF {
				runeUnits = 2
			}
			if units+runeUnits > maxUnits-24 {
				break
			}
			start--
			units += runeUnits
		}
		result = "…(output truncated)\n" + string(runes[start:])
	}
	return "<b>An error occurred while updating!</b>\n\n<code>" + html.EscapeString(result) + "</code>"
}
