package fonts

import _ "embed"

// FamilyName is the CSS/PDF font family name of the embedded fonts.
const FamilyName = "Vazirmatn"

//go:embed Vazirmatn-Regular.ttf
var regular []byte

//go:embed Vazirmatn-Bold.ttf
var bold []byte

// Regular returns the Vazirmatn Regular TrueType font. The returned slice is a
// copy and safe to modify.
func Regular() []byte { return append([]byte(nil), regular...) }

// Bold returns the Vazirmatn Bold TrueType font. The returned slice is a copy
// and safe to modify.
func Bold() []byte { return append([]byte(nil), bold...) }
