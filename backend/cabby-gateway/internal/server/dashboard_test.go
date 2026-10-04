package server

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const requestsDashboard = "../../../../deploy/monitoring/grafana/dashboards/gateway-requests.json"

type dashboardPanel struct {
	Title   string `json:"title"`
	GridPos struct {
		W int `json:"w"`
		X int `json:"x"`
		Y int `json:"y"`
	} `json:"gridPos"`
	Targets []struct {
		Expr string `json:"expr"`
	} `json:"targets"`
}

func loadRequestsDashboard(t *testing.T) (uid string, panels []dashboardPanel) {
	t.Helper()
	raw, err := os.ReadFile(requestsDashboard)
	if err != nil {
		t.Fatalf("read the requests dashboard: %v", err)
	}
	var dashboard struct {
		UID    string           `json:"uid"`
		Panels []dashboardPanel `json:"panels"`
	}
	if err := json.Unmarshal(raw, &dashboard); err != nil {
		t.Fatalf("the requests dashboard is not valid JSON: %v", err)
	}
	return dashboard.UID, dashboard.Panels
}

// TestRequestsDashboardLayout is FR-002, FR-005 and FR-013–FR-016: the table on the full width on
// top, then the pairs of graphs the spec names, in its order.
func TestRequestsDashboardLayout(t *testing.T) {
	uid, panels := loadRequestsDashboard(t)
	if uid != "cabby-gateway-requests" {
		t.Errorf("uid = %q, want cabby-gateway-requests", uid)
	}

	type place struct {
		title   string
		x, y, w int
	}
	want := []place{
		{"Запросы по операциям", 0, 0, 24},
		{"Запросы", 0, 10, 12},
		{"Ошибки", 12, 10, 12},
		{"RPS Запросы", 0, 19, 12},
		{"RPS ошибки", 12, 19, 12},
	}
	if len(panels) != len(want) {
		t.Fatalf("the dashboard has %d panels, want %d", len(panels), len(want))
	}
	byTitle := map[string]dashboardPanel{}
	for _, panel := range panels {
		byTitle[panel.Title] = panel
	}
	for _, w := range want {
		panel, found := byTitle[w.title]
		if !found {
			t.Errorf("panel %q is missing", w.title)
			continue
		}
		if panel.GridPos.X != w.x || panel.GridPos.Y != w.y || panel.GridPos.W != w.w {
			t.Errorf("panel %q at x=%d y=%d w=%d, want x=%d y=%d w=%d",
				w.title, panel.GridPos.X, panel.GridPos.Y, panel.GridPos.W, w.x, w.y, w.w)
		}
	}
}

// TestRequestsDashboardNamesNoOperation is FR-006: a query reads the request counter and groups by
// operation, so an operation added later is on the dashboard without an edit of it.
func TestRequestsDashboardNamesNoOperation(t *testing.T) {
	_, panels := loadRequestsDashboard(t)
	for _, panel := range panels {
		if len(panel.Targets) == 0 {
			t.Errorf("panel %q has no query", panel.Title)
		}
		for _, target := range panel.Targets {
			if !strings.Contains(target.Expr, "cabby_gateway_requests_total") {
				t.Errorf("panel %q reads something other than the request counter: %s", panel.Title, target.Expr)
			}
			for _, operation := range requestOperations {
				if strings.Contains(target.Expr, `"`+operation+`"`) {
					t.Errorf("panel %q names the operation %q in a query: %s", panel.Title, operation, target.Expr)
				}
			}
		}
	}
}

// TestRequestsDashboardIntervalGraphsAreNotCumulative is FR-013 and FR-014: the curves count the
// requests of each minute, with a total and a line per operation.
func TestRequestsDashboardIntervalGraphsAreNotCumulative(t *testing.T) {
	_, panels := loadRequestsDashboard(t)
	for _, panel := range panels {
		if panel.Title != "Запросы" && panel.Title != "Ошибки" {
			continue
		}
		var total, perOperation bool
		for _, target := range panel.Targets {
			if !strings.Contains(target.Expr, "increase(") || !strings.Contains(target.Expr, "[1m]") {
				t.Errorf("panel %q: %s is not a count per minute", panel.Title, target.Expr)
			}
			if strings.Contains(target.Expr, "by (operation)") {
				perOperation = true
			} else {
				total = true
			}
			if panel.Title == "Ошибки" && !strings.Contains(target.Expr, `outcome!="success"`) {
				t.Errorf("panel %q counts successes too: %s", panel.Title, target.Expr)
			}
		}
		if !total || !perOperation {
			t.Errorf("panel %q needs a total line and a line per operation", panel.Title)
		}
	}
}
