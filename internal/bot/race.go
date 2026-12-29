package bot

import (
	"fmt"
	"strings"
)

func raceTrack(r Race) string {
	var lines []string
	for i, name := range r.Runners {
		position := 0
		if i < len(r.Positions) {
			position = min(20, max(0, r.Positions[i]))
		}
		lines = append(lines, fmt.Sprintf("%d. `%s🏇%s🏁` **%s**", i+1, strings.Repeat("▬", position), strings.Repeat("·", 20-position), name))
	}
	return strings.Join(lines, "\n")
}
