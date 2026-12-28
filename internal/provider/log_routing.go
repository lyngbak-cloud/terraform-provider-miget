package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/lyngbak-cloud/lyngbak-go"
)

const (
	logOn       = "on"
	logOff      = "off"
	logInherit  = "inherit"
	logPageSize = 500
)

type logTarget struct {
	level string
	uuid  string
}

func (t logTarget) String() string {
	return strings.TrimSpace(t.level + " " + t.uuid)
}

func findLogRows(ctx context.Context, client *lyngbak.Client, receiver string, targets []logTarget) (map[logTarget]lyngbak.LogRoutingRow, error) {
	missing := make(map[logTarget]bool, len(targets))
	for _, target := range targets {
		missing[target] = true
	}
	found := make(map[logTarget]lyngbak.LogRoutingRow, len(targets))
	for page := 1; len(missing) > 0; page++ {
		got, err := client.LogRouting.Get(ctx, &lyngbak.LogRoutingOptions{ReceiverUUID: receiver, Page: page, Limit: logPageSize})
		if err != nil {
			return nil, err
		}
		for _, row := range got.Rows {
			target := logTarget{level: row.Level, uuid: row.UUID}
			if row.Level == "workspace" {
				target.uuid = ""
			}
			if missing[target] || row.Level == "project" {
				found[target] = row
				delete(missing, target)
			}
		}
		if len(got.Rows) == 0 || page*logPageSize >= got.Pagination.Total {
			break
		}
	}
	return found, nil
}

func explainLogError(err error) error {
	var apiErr *lyngbak.APIError
	if !errors.As(err, &apiErr) {
		return err
	}
	if len(apiErr.RefusedCells) > 0 {
		refused := make([]string, len(apiErr.RefusedCells))
		for i, cell := range apiErr.RefusedCells {
			refused[i] = fmt.Sprintf("%s %s to %s: %s", cell.Level, cell.UUID, cell.Value, cell.Error)
		}
		err = fmt.Errorf("the API refused to set %s", strings.Join(refused, "; "))
	}
	switch apiErr.StatusCode {
	case http.StatusForbidden:
		return fmt.Errorf("%w\n\nLog receivers and log storage need a personal API token whose role has the workspace:integrations permission. A workspace API token cannot hold it.", err)
	case http.StatusNotFound:
		return fmt.Errorf("%w\n\nCheck api_url and workspace_id. This API may not offer log receivers and log storage yet.", err)
	}
	return err
}
