package ghapi

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// An App slug as it appears in the login of its bot account.
var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

// AttributeStatuses sets the App of the commit statuses that a requirement bound
// to an App depends on. The combined status does not say who posted one; the
// list of statuses names the bot account, "<slug>[bot]", which only the App with
// that slug can be. Anything else stays unattributed and so does not count.
func (c *Client) AttributeStatuses(sha string, required []Required, checks []Check) ([]Check, error) {
	var wanted []int // statuses to attribute
	for i, ch := range checks {
		if ch.Status && slices.ContainsFunc(required, func(r Required) bool { return r.App != 0 && r.Context == ch.Name }) {
			wanted = append(wanted, i)
		}
	}
	if len(wanted) == 0 {
		return checks, nil
	}
	if !shaPattern.MatchString(sha) {
		return nil, fmt.Errorf("%q is not a full commit hash", sha)
	}
	var list []struct {
		Context string `json:"context"`
		State   string `json:"state"`
		Creator *struct {
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"creator"`
	}
	if err := c.rest.Get(fmt.Sprintf("repos/%s/commits/%s/statuses?per_page=%d", c.repo, sha, perPage), &list); err != nil {
		return nil, fmt.Errorf("reading who posted the statuses of %s: %w", sha[:12], err)
	}
	out := slices.Clone(checks)
	apps := map[string]int64{}
	for _, i := range wanted {
		// Newest first: the first one of a context is the one in force. One
		// that is not in the page stays unattributed, which blocks.
		for _, s := range list {
			if s.Context != out[i].Name {
				continue
			}
			// The two reads are separate: a status that changed in between
			// stays unattributed.
			passed := out[i].Conclusion == "success"
			if s.Creator == nil || s.Creator.Type != "Bot" || (s.State == "success") != passed {
				break
			}
			slug, bot := strings.CutSuffix(s.Creator.Login, "[bot]")
			if !bot || !slugPattern.MatchString(slug) {
				break
			}
			id, known := apps[slug]
			if !known {
				var app struct {
					ID int64 `json:"id"`
				}
				if err := c.rest.Get("apps/"+slug, &app); err != nil {
					return nil, fmt.Errorf("reading the app %s: %w", slug, err)
				}
				id = app.ID
				apps[slug] = id
			}
			out[i].App = id
			break
		}
	}
	return out, nil
}
