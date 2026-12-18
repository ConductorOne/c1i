package cmd

import (
	"fmt"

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

var connectorsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List connectors for an app or across all apps (NDJSON output)",
	Long: `List connectors for one app (--app-id) or all apps (omit --app-id).

Without --app-id, c1i pages through every application and lists its connectors
in turn; each row includes app_id. Per-app errors are reported to stderr and
the listing continues with remaining apps. --page-token requires --app-id.

"connectors debuggable" lists connectors across all apps from a single
endpoint, but it only returns connectors the caller is authorized to manage,
with sync metadata only (appId, connectorId, displayName, catalogId, authored,
syncStatus, lastCompletedAt). Use "connectors list" for the full connector
object including config.`,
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

		apps, err := collectPages(c, pageSpec[appListItem]{
			Route: "GET /api/v1/apps",
			Fetch: getPage(cmd.Context(), "/api/v1/apps", nil),
			Parse: parseList[appListItem],
			ID:    func(a appListItem) string { return a.ID },
		})
		if err != nil {
			return err
		}

		enc := newEmitter(cmd)
		limit := getIntFlag(cmd, "limit")
		pageSize := pageSizeFlag(cmd)

		for _, app := range apps {
			if app.ID == "" {
				continue
			}
			if limit > 0 && enc.Written() >= limit {
				break
			}
			path := client.Path("/api/v1/apps/%s/connectors", app.ID)
			s := pageSpec[connectorListItem]{
				Route:    "GET " + path,
				Fetch:    getPage(cmd.Context(), path, nil),
				Parse:    parseList[connectorListItem],
				ID:       func(it connectorListItem) string { return it.Connector.ID },
				Rows:     rowFn(connectorRow),
				Enc:      enc,
				Limit:    limit,
				PageSize: pageSize,
			}
			if err := runPages(cmd, c, s); err != nil {
				notice(cmd, noticeInfo, fmt.Sprintf("Warning: connectors list --app-id %s: %v", app.ID, err), nil)
			}
		}
		return nil
	},
}

func init() {
	connectorsListCmd.Flags().String("app-id", "", "Application ID; omit to list connectors across all apps")
	addPaginationFlags(connectorsListCmd)
	connectorsCmd.AddCommand(connectorsListCmd)
}
