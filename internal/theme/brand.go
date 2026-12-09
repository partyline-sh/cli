package theme

import "fmt"

// Brand palette: amber phone.
var AmberRGB = [3]int{0xff, 0x98, 0x38}

// HexRGB renders a colour for consumers such as tmux that accept hex strings.
func HexRGB(rgb [3]int) string { return fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2]) }
