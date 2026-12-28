package pd

import (
	"context"
	"errors"
)

// Team is the part of a PD team the tool uses.
type Team struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type teamEnvelope struct {
	Team *Team `json:"team"`
}

func (e *teamEnvelope) validate() error {
	if e.Team == nil {
		return errors.New(`no "team" object`)
	}
	return nil
}

// GetTeam checks that a team exists. PD answers an unknown team_ids[] filter
// with an empty user list, so `list --team-id` calls this first to tell a
// mistyped team from an empty one. A 404 is returned as *TeamNotFoundError.
func (c *Client) GetTeam(ctx context.Context, id string) (Team, error) {
	if !validID.MatchString(id) {
		return Team{}, invalidID(id)
	}
	var env teamEnvelope
	if err := c.get(ctx, "/teams/"+id, nil, &env); err != nil {
		var ae *APIError
		if errors.As(err, &ae) && ae.Kind == KindNotFound {
			return Team{}, &TeamNotFoundError{ID: id, API: ae}
		}
		return Team{}, err
	}
	return *env.Team, nil
}
