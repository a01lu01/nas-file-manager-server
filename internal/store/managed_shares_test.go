package store

import (
	"context"
	"testing"
)

func TestManagedSharesOrderAndScope(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	addVideo := func(id, owner, root string, created, expiry, revoked int64) {
		t.Helper()
		if _, err := db.db.ExecContext(ctx, "INSERT INTO video_shares("+shareColumns+") VALUES(?,?,?,'video',?,?,?)",
			id, owner, root, created, expiry, revoked); err != nil {
			t.Fatal(err)
		}
	}
	addFolder := func(id, owner, root string, created, expiry int64) {
		t.Helper()
		if _, err := db.db.ExecContext(ctx, "INSERT INTO folder_shares("+folderShareColumns+") VALUES(?,?,?,'local','identity','remote','readable','Folder',?,?,0)",
			id, owner, root, created, expiry); err != nil {
			t.Fatal(err)
		}
	}

	const now = 1000
	// IDs and timestamps can tie between the independent share tables.
	addVideo("tied", "owner", "root", 700, 900, 0)
	addFolder("tied", "owner", "root", 700, 1100)
	addVideo("revoked", "owner", "root", 600, 1100, 800)
	addVideo("other-owner", "other", "root", 800, 1100, 0)
	addFolder("other-root", "owner", "other", 850, 1100)

	list := func(filter ShareListFilter, limit int) []ManagedShare {
		t.Helper()
		filter.Now = now
		items, err := db.ListManagedShares(ctx, "owner", []string{"root"}, filter, limit)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	items := list(ShareListFilter{}, 1)
	if len(items) != 1 || items[0].Kind != "video" || items[0].Status != "expired" {
		t.Fatal("newest share", items)
	}
	first := items[0]
	items = list(ShareListFilter{After: ShareCursor{CreatedMS: first.CreatedMS, ID: first.ID, Kind: first.Kind}}, 4)
	if len(items) != 2 || items[0].Kind != "folder" || items[0].Status != "active" || items[1].Status != "revoked" {
		t.Fatal("cursor skipped a tied share or crossed its scope", items)
	}
	items = list(ShareListFilter{Kind: "folder", Status: "active"}, 4)
	if len(items) != 1 || items[0].Folder.Path != "Folder" || items[0].Folder.RootID != "root" {
		t.Fatal("kind and status filter", items)
	}
}
