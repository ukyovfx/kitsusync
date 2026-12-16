package setup

import (
	"strings"

	"app/src/model"

	"gorm.io/gorm"
)

// serviceAccountFilter is the studio's one judgement of which Kitsu person is a
// service or automation account rather than a human team member. The same
// judgement keeps those accounts out of the unlinked-member banner count and out
// of the User Linking mapping list, so both pages agree on who the humans are.
type serviceAccountFilter struct {
	botEmail string
	hidden   map[string]bool
}

func newServiceAccountFilter(db *gorm.DB) serviceAccountFilter {
	return serviceAccountFilter{botEmail: botAccountEmail(db), hidden: model.HiddenTeamPersonIDSet(db)}
}

// excludes reports whether a Kitsu identity is a service account: Kitsu's own
// bot flag, KitsuSync's own Kitsu account, or a person the studio hid from the
// Production Team display.
func (f serviceAccountFilter) excludes(personID, email string, isBot bool) bool {
	if isBot {
		return true
	}
	personID = strings.TrimSpace(personID)
	if personID != "" && f.hidden[personID] {
		return true
	}
	return f.botEmail != "" && strings.EqualFold(strings.TrimSpace(email), f.botEmail)
}

// excludesPerson is the KitsuPerson form used by pages that read the full
// person list.
func (f serviceAccountFilter) excludesPerson(person KitsuPerson) bool {
	return f.excludes(person.ID, person.Email, person.IsBot)
}
