package creditallocationuc

import (
	"regexp"
	"strings"
)

var groupCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

func validActor(actor string) bool { return strings.TrimSpace(actor) != "" && len(actor) <= 256 }
