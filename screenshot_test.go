package main

// Renders the README screenshots from made-up demo data:
//
//	go test -run Screenshot . && python3 docs/ansi2svg.py docs/*.ansi

import (
	"os"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func demoFolders() []Folder {
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	h := time.Hour
	mk := func(path string, ss ...Session) Folder {
		f := Folder{Path: path, Sessions: ss}
		for i := range f.Sessions {
			f.Sessions[i].CWD = path
			if f.Sessions[i].LastActive.After(f.LastActive) {
				f.LastActive = f.Sessions[i].LastActive
			}
		}
		return f
	}
	return []Folder{
		mk("/mnt/c/work/git/projects/Acme.Billing.Development.Workspace",
			Session{ID: "1", Name: "invoice-export", Preview: "ship it, then open the PR", LastActive: ago(4 * time.Minute)},
			Session{ID: "2", Name: "tax-rules", Preview: "add a test for the zero-rated case", LastActive: ago(3 * h)},
			Session{ID: "3", Preview: "why is the nightly sync slow?", LastActive: ago(26 * h)},
			Session{ID: "4", Name: "billing-api", Preview: "rename the endpoint to /v2/invoices", LastActive: ago(5 * 24 * h)},
		),
		mk("/mnt/c/work/git/projects/Acme.Inventory.Development.Workspace",
			Session{ID: "5", Name: "stock-alerts", Preview: "only alert once per SKU per day", LastActive: ago(40 * time.Minute)},
			Session{ID: "6", Preview: "summarize what changed this week", LastActive: ago(2 * 24 * h)},
		),
		mk("/home/dev/src/dotfiles",
			Session{ID: "7", Name: "tmux-config", Preview: "make the status bar show the git branch", LastActive: ago(2 * h)},
		),
		mk("/mnt/c/work/git/web/Acme.Website",
			Session{ID: "8", Name: "pricing-page", Preview: "the table overflows on mobile, fix it", LastActive: ago(7 * h)},
			Session{ID: "9", Name: "blog-migration", Preview: "keep the old URLs as redirects", LastActive: ago(9 * 24 * h)},
		),
		mk("/mnt/c/work/temp/log-analyzer",
			Session{ID: "10", Preview: "group errors by request id", LastActive: ago(30 * h)},
		),
		mk("/mnt/c/work/git/projects/Acme.Integration.Workspace/Acme.Shipping.Plugin",
			Session{ID: "11", Name: "label-printing", Preview: "retry when the printer is offline", LastActive: ago(3 * 24 * h)},
		),
		mk("/mnt/c/work/clients/northwind",
			Session{ID: "12", Name: "data-import", Preview: "map their CSV columns to our schema", LastActive: ago(12 * 24 * h)},
		),
	}
}

func TestScreenshot(t *testing.T) {
	lipgloss.SetColorProfile(termenv.ANSI256)
	os.Setenv("HOME", "/home/dev")
	folders := demoFolders()
	base := model{folders: folders, short: newShortener(folders), w: 100, h: 16}
	base.short.home = "/home/dev"
	for _, f := range folders {
		base.all = append(base.all, f.Sessions...)
	}
	sortAll(base.all)

	folderView := base
	folderView.fIdx, folderView.pane, folderView.sIdx = 0, 1, 1

	allView := base
	allView.allView, allView.aIdx = true, 2

	shots := map[string]model{"docs/folders.ansi": folderView, "docs/all-sessions.ansi": allView}
	os.MkdirAll("docs", 0o755)
	for path, m := range shots {
		if err := os.WriteFile(path, []byte(m.View()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
