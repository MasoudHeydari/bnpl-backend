package merchantparticipationrs

import "fmt"

func errInvalid(field string) error {
	return fmt.Errorf("invalid %s", field)
}
