package pd

import (
	"context"
	"errors"
	"net/url"
	"strconv"
)

// pagingCap is PD's limit on offset+limit for offset paging.
const pagingCap = 10000

// ContactMethod is one of a user's contact methods, as returned inline by
// GET /users?include[]=contact_methods.
type ContactMethod struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Label       string `json:"label"`
	Address     string `json:"address"`
	CountryCode int    `json:"country_code"` // an integer in live data; missing means 0
}

// User is the part of a PD user that `list` shows. The contact_methods tag is
// required: encoding/json ignores case when matching names, but not
// underscores.
type User struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Email          string          `json:"email"`
	ContactMethods []ContactMethod `json:"contact_methods"`
}

// ListFilter narrows ListUsers. Both fields are passed to PD unchanged.
type ListFilter struct {
	Query  string
	TeamID string
}

type usersPage struct {
	Users []User `json:"users"`
	More  bool   `json:"more"`
}

// ListUsers pages through GET /users.
//
// onFirstPage is called exactly once, after the first successful response
// and before any onPage call, even when that page is empty. onPage is called
// with each page's users that haven't been seen before, and only when there
// is at least one. An error from either callback stops paging and is
// returned unchanged.
func (c *Client) ListUsers(ctx context.Context, f ListFilter, pageSize int,
	onFirstPage func() error, onPage func([]User) error) error {

	seen := make(map[string]bool)
	first := true
	for offset := 0; ; {
		limit := min(pageSize, pagingCap-offset)
		if limit <= 0 {
			return ErrPagingCap
		}
		q := url.Values{
			"include[]": {"contact_methods"},
			"limit":     {strconv.Itoa(limit)},
			"offset":    {strconv.Itoa(offset)},
		}
		if f.Query != "" {
			q.Set("query", f.Query)
		}
		if f.TeamID != "" {
			q.Set("team_ids[]", f.TeamID)
		}
		var page usersPage
		if err := c.get(ctx, "/users", q, &page); err != nil {
			return err
		}
		if first {
			first = false
			if err := onFirstPage(); err != nil {
				return err
			}
		}
		var fresh []User
		for _, u := range page.Users {
			if !seen[u.ID] {
				seen[u.ID] = true
				fresh = append(fresh, u)
			}
		}
		if len(fresh) > 0 {
			if err := onPage(fresh); err != nil {
				return err
			}
		}
		if !page.More {
			return nil
		}
		if len(page.Users) == 0 {
			return &PagingStalledError{Offset: offset}
		}
		offset += len(page.Users)
	}
}

// userEnvelope is the body of GET /users/{id}.
type userEnvelope struct {
	User map[string]any `json:"user"`
}

func (e *userEnvelope) validate() error {
	if e.User == nil {
		return errors.New(`no "user" object`)
	}
	return nil
}

// GetUser returns every field PD sends for one user, with full contact
// methods, notification rules and teams. It returns a map, not a struct, so
// undocumented fields are kept. Numbers are json.Number.
func (c *Client) GetUser(ctx context.Context, id string) (map[string]any, error) {
	if !validID.MatchString(id) {
		return nil, invalidID(id)
	}
	q := url.Values{"include[]": {"contact_methods", "notification_rules", "teams"}}
	var env userEnvelope
	if err := c.get(ctx, "/users/"+id, q, &env); err != nil {
		return nil, err
	}
	return env.User, nil
}
