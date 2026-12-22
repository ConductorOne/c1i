package cmd

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
)

// connectorListItem is one row of GET /api/v1/apps/{appId}/connectors.
type connectorListItem struct {
	Connector struct {
		ID          string `json:"id"`
		AppID       string `json:"appId"`
		DisplayName string `json:"displayName"`
		Status      struct {
			Status string `json:"status"`
		} `json:"status"`
		DeletedAt string `json:"deletedAt"`
	} `json:"connector"`
}

// connectorRow flattens a connectorListItem into the NDJSON output row.
// deleted_at is nil, not "", on a live connector.
func connectorRow(item connectorListItem) map[string]any {
	conn := item.Connector
	return map[string]any{
		"id":           nilIfEmpty(conn.ID),
		"app_id":       nilIfEmpty(conn.AppID),
		"display_name": nilIfEmpty(conn.DisplayName),
		"status":       nilIfEmpty(conn.Status.Status),
		"deleted_at":   nilIfEmpty(conn.DeletedAt),
	}
}

// connectorsFanOutError reports a fan-out in which some apps' connectors
// could not be listed. It wraps the first failure so the exit code keeps that
// failure's class.
type connectorsFanOutError struct {
	failed, total int
	firstApp      string
	first         error
}

func (e *connectorsFanOutError) Error() string {
	return fmt.Sprintf("connectors list: results are INCOMPLETE: %d of %d apps failed; first (app %s): %v",
		e.failed, e.total, e.firstApp, e.first)
}

func (e *connectorsFanOutError) Unwrap() error { return e.first }

// fanOutStops reports whether err means later apps cannot succeed either: a
// 401, a token failure, a 429 that outlasted its retries, or cancellation.
// Cancellation is read from the run's context: a per-attempt timeout also
// matches context.DeadlineExceeded but fails only its own app.
func fanOutStops(cmd *cobra.Command, err error) bool {
	if cmd.Context().Err() != nil {
		return true
	}
	var apiErr *client.APIError
	if errors.As(err, &apiErr) &&
		(apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusTooManyRequests) {
		return true
	}
	var authErr *client.AuthError
	return errors.As(err, &authErr)
}

var connectorsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List connectors for an app or across all apps (NDJSON output)",
	Long: `List connectors for one app (--app-id) or all apps (omit --app-id).

Rows carry id, app_id, display_name, status and deleted_at (null for a live
connector). For the full connector object, use
"connectors get <connector-id> --app-id <id>".

Without --app-id, c1i pages through every application the caller can list and
lists each one's connectors in turn; app_id falls back to the app being listed
when the connector omits it. An app whose connectors cannot be listed is
reported on stderr and the listing continues with the remaining apps, then
exits non-zero with the first failure's exit code. An app row without an id
fails the run (exit 6): it is reported and counted as a failed app when other
rows on its apps page have ids, but an apps page where no row has an id stops
the run before any connectors are listed. An authentication failure (a 401,
or no token could be obtained), a rate limit (a 429 after retries), a stdout
write error or a canceled run stops at once. --page-token requires --app-id.

"connectors debuggable" instead pages one tenant-wide endpoint. It covers
only connectors the caller is authorized to manage, with its own row shape;
see "connectors debuggable --help".`,
	RunE: func(cmd *cobra.Command, args []string) error {
		appID, _ := cmd.Flags().GetString("app-id")

		// --page-token without --app-id is a usage error; check before auth.
		if appID == "" && pageTokenGiven(cmd) {
			return &usageError{fmt.Errorf("--page-token requires --app-id")}
		}

		c, err := listClientFor(cmd)
		if err != nil {
			return err
		}

		if appID != "" {
			path := client.Path("/api/v1/apps/%s/connectors", appID)
			return listPages(cmd, c, pageSpec[connectorListItem]{
				Route: "GET " + path,
				Fetch: getPage(cmd.Context(), path, nil),
				Parse: parseList[connectorListItem],
				ID:    func(it connectorListItem) string { return it.Connector.ID },
				Rows:  rowFn(connectorRow),
			})
		}
		return listConnectorsAcrossApps(cmd, c)
	},
}

// listConnectorsAcrossApps lists every app's connectors, continuing past a
// per-app failure and returning a connectorsFanOutError at the end.
func listConnectorsAcrossApps(cmd *cobra.Command, c *client.Client) error {
	apps, err := collectPages(c, pageSpec[appListItem]{
		Route: "GET /api/v1/apps",
		Fetch: getPage(cmd.Context(), "/api/v1/apps", nil),
		Parse: parseList[appListItem],
		ID:    func(a appListItem) string { return a.ID },
	})
	if err != nil {
		return err
	}
	// The pager keeps a whole page when any id on it is new, so an app id can
	// repeat across pages; list each app once.
	var ids []string
	var idless []error
	seen := map[string]bool{}
	for i, app := range apps {
		if app.ID != "" {
			if !seen[app.ID] {
				seen[app.ID] = true
				ids = append(ids, app.ID)
			}
			continue
		}
		// Its connectors cannot be listed, so the result would be silently short.
		idless = append(idless, &nonJSONResponseError{fmt.Errorf("GET /api/v1/apps: app row %d has no id", i+1)})
	}
	var fanErr *connectorsFanOutError
	fail := func(app string, err error) {
		if fanErr == nil {
			fanErr = &connectorsFanOutError{total: len(ids) + len(idless), firstApp: app, first: err}
		}
		fanErr.failed++
	}
	for _, err := range idless {
		notice(cmd, noticeInfo, fmt.Sprintf("Warning: connectors list: %v", err),
			map[string]any{"app_id": nil})
		fail("(no id)", err)
	}

	enc := newEmitter(cmd)
	limit := getIntFlag(cmd, "limit")
	pageSize := pageSizeFlag(cmd)
	// A stdout write error fails every later app too, so it ends the run.
	var sinkErr error
	sink := func(row any) error {
		if err := enc.Encode(row); err != nil {
			sinkErr = err
			return err
		}
		return nil
	}

	// No --limit check here: runPages sends nothing once enc has met it.
	for _, id := range ids {
		if err := cmd.Context().Err(); err != nil {
			return err
		}
		path := client.Path("/api/v1/apps/%s/connectors", id)
		err := runPages(cmd, c, pageSpec[connectorListItem]{
			Route: "GET " + path,
			Fetch: getPage(cmd.Context(), path, nil),
			Parse: parseList[connectorListItem],
			ID:    func(it connectorListItem) string { return it.Connector.ID },
			Rows: func(it connectorListItem) []any {
				if it.Connector.AppID == "" {
					it.Connector.AppID = id
				}
				return []any{connectorRow(it)}
			},
			Sink:         sink,
			Enc:          enc,
			Limit:        limit,
			PageSize:     pageSize,
			NoticeFields: map[string]any{"app_id": id},
		})
		if err == nil {
			continue
		}
		if sinkErr != nil || fanOutStops(cmd, err) {
			return err
		}
		var warned *warnedError
		if !errors.As(err, &warned) {
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: connectors list --app-id %s: %v", id, err),
				map[string]any{"app_id": id})
		}
		fail(id, err)
	}
	if fanErr != nil {
		return fanErr
	}
	return nil
}

func init() {
	connectorsListCmd.Flags().String("app-id", "", "Application ID; omit to list connectors across all apps")
	addPaginationFlags(connectorsListCmd)
	connectorsCmd.AddCommand(connectorsListCmd)
}
