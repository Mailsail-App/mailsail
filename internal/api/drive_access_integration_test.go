//go:build integration

package api

import (
	"testing"

	"github.com/mailsail-app/mailsail/internal/drive"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
)

func TestDriveSharingInsideWorkspace(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	ana, anaM := e.member(owner, "ana@northquay.co", "member")
	ben, benM := e.member(owner, "ben@northquay.co", "member")

	var plans drive.Item
	owner.post("/drive/folders", map[string]any{"name": "Plans"}).want(200).decode(&plans)
	file := owner.uploadFile(&plans.ID, "budget.txt", []byte("numbers"))
	pid := plans.ID.String()

	// Nobody else sees it yet.
	ana.get("/drive/items/"+pid).wantError(404, "not_found")
	ana.get("/drive/items/"+file.ID.String()+"/download").wantError(404, "not_found")

	// Validation.
	owner.post("/drive/items/"+pid+"/access", map[string]any{"email": "ana@northquay.co", "role": "admin"}).wantError(400, "invalid_role")
	owner.post("/drive/items/"+pid+"/access", map[string]any{"role": "viewer"}).wantError(400, "invalid_grantee")
	owner.post("/drive/items/"+pid+"/access", map[string]any{"email": "nobody@northquay.co", "role": "viewer"}).wantError(400, "unknown_person")
	owner.post("/drive/items/"+pid+"/access", map[string]any{"email": "owner@northquay.co", "role": "viewer"}).wantError(400, "owner_has_access")
	ana.post("/drive/items/"+pid+"/access", map[string]any{"email": "ana@northquay.co", "role": "editor"}).wantError(404, "not_found")

	// Shared with Ana for viewing.
	var g drive.Grant
	owner.post("/drive/items/"+pid+"/access", map[string]any{"email": "ANA@northquay.co", "role": "viewer"}).want(200).decode(&g)
	if g.User == nil || g.User.ID != anaM.ID || g.Role != "viewer" {
		t.Fatalf("grant: %+v", g)
	}
	var shared []drive.Item
	ana.get("/drive/shared").want(200).decode(&shared)
	if len(shared) != 1 || shared[0].ID != plans.ID || shared[0].Role != "viewer" || shared[0].Owner == nil || shared[0].Owner.Email != "owner@northquay.co" {
		t.Fatalf("shared with ana: %+v", shared)
	}
	l := ana.listDrive(pid)
	if names(l.Items) != "budget.txt" || l.Items[0].Role != "viewer" || len(l.Path) != 1 {
		t.Fatalf("ana's view of the folder: %+v", l)
	}
	if body := string(ana.get("/drive/items/" + file.ID.String() + "/download").want(200).Body); body != "numbers" {
		t.Fatalf("download: %q", body)
	}
	var found []drive.Item
	ana.get("/drive/search?q=budget").want(200).decode(&found)
	if len(found) != 1 {
		t.Fatalf("search: %+v", found)
	}
	// A viewer cannot change anything, nor see who else has access.
	ana.do("PATCH", "/drive/items/"+file.ID.String(), map[string]any{"name": "mine.txt"}).wantError(403, "view_only")
	ana.do("DELETE", "/drive/items/"+file.ID.String(), nil).wantError(403, "view_only")
	ana.post("/drive/folders", map[string]any{"name": "x", "parent_id": plans.ID}).wantError(403, "view_only")
	ana.post("/drive/uploads", map[string]any{"name": "x", "size": 1, "parent_id": plans.ID}).wantError(403, "view_only")
	ana.get("/drive/items/"+pid+"/access").wantError(403, "view_only")
	ana.post("/drive/items/"+pid+"/shares", map[string]any{}).wantError(404, "not_found")

	// As an editor, through a group.
	var team directory.GroupView
	owner.post("/admin/groups", map[string]any{"name": "Finance"}).want(200).decode(&team)
	owner.do("PUT", "/groups/"+team.ID.String()+"/members/"+benM.ID.String(), map[string]string{}).want(204)
	owner.post("/drive/items/"+pid+"/access", map[string]any{"group_id": team.ID, "role": "editor"}).want(200)
	var access []drive.Grant
	owner.get("/drive/items/" + pid + "/access").want(200).decode(&access)
	if len(access) != 2 || access[1].Group == nil || access[1].Group.Name != "Finance" {
		t.Fatalf("access: %+v", access)
	}
	// Ben adds to the folder; what he adds belongs to the folder's owner.
	added := ben.uploadFile(&plans.ID, "forecast.txt", []byte("more"))
	if added.Role != "editor" {
		t.Fatalf("added: %+v", added)
	}
	var sub drive.Item
	ben.post("/drive/folders", map[string]any{"name": "Q1", "parent_id": plans.ID}).want(200).decode(&sub)
	ben.do("PATCH", "/drive/items/"+added.ID.String(), map[string]any{"name": "forecast-2027.txt", "parent_id": sub.ID}).want(200)
	if names(owner.listDrive(sub.ID.String()).Items) != "forecast-2027.txt" {
		t.Fatal("the owner does not see the editor's changes")
	}
	// Into his own drive: no.
	var own drive.Item
	ben.post("/drive/folders", map[string]any{"name": "Mine"}).want(200).decode(&own)
	ben.do("PATCH", "/drive/items/"+added.ID.String(), map[string]any{"parent_id": own.ID}).wantError(400, "invalid_move")
	ben.do("PATCH", "/drive/items/"+added.ID.String(), map[string]any{"move_to_top": true}).wantError(403, "view_only")
	// He may share further, as an editor.
	ben.post("/drive/items/"+sub.ID.String()+"/access", map[string]any{"email": "ana@northquay.co", "role": "editor"}).want(200)
	ana.uploadFile(&sub.ID, "notes.txt", []byte("n"))
	var usage drive.Usage
	owner.get("/drive/usage").want(200).decode(&usage)
	if usage.Drive != int64(len("numbers")+len("more")+len("n")) {
		t.Fatalf("owner's drive usage %d", usage.Drive)
	}

	// Trashed by an editor: gone for the others, in the owner's trash.
	ben.do("DELETE", "/drive/items/"+sub.ID.String(), nil).want(204)
	ana.get("/drive/items/"+sub.ID.String()).wantError(404, "not_found")
	var trash []drive.Item
	owner.get("/drive/trash").want(200).decode(&trash)
	if len(trash) != 1 || trash[0].ID != sub.ID {
		t.Fatalf("owner's trash: %+v", trash)
	}
	ben.get("/drive/trash").want(200).decode(&trash)
	if len(trash) != 0 {
		t.Fatalf("editor's trash: %+v", trash)
	}

	// Leaving, and taking access away.
	ana.do("DELETE", "/drive/items/"+pid+"/access/"+g.ID.String(), nil).want(204)
	ana.get("/drive/shared").want(200).decode(&shared)
	if len(shared) != 0 {
		t.Fatalf("after leaving: %+v", shared)
	}
	owner.do("DELETE", "/groups/"+team.ID.String()+"/members/"+benM.ID.String(), nil).want(204)
	ben.get("/drive/items/"+pid).wantError(404, "not_found")
	var entries []struct {
		Action string `json:"action"`
	}
	owner.get("/admin/audit-logs?limit=200").want(200).decode(&entries)
	seen := map[string]bool{}
	for _, en := range entries {
		seen[en.Action] = true
	}
	if !seen["drive.share"] || !seen["drive.unshare"] {
		t.Fatalf("audit log: %v", seen)
	}
}
