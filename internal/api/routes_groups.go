package api

import (
	"net/http"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
)

type groupMemberBody struct {
	// Role is "member" (the default) or "manager".
	Role string `json:"role"`
}

// groupRoutes manage groups: admins create and change them, managers
// change their members, and everyone may list them.
func (a *app) groupRoutes() []Route {
	dir := a.d.Directory
	return []Route{
		{Method: "GET", Path: "/groups", Summary: "The workspace's groups and their members", Access: Authenticated, Response: []directory.GroupView{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return dir.Groups(r.Context(), id)
			}},
		{Method: "GET", Path: "/groups/{id}", Summary: "One group", Access: Authenticated, Response: directory.GroupView{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				gid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return dir.Group(r.Context(), id, gid)
			}},
		{Method: "POST", Path: "/admin/groups", Summary: "Add a group; with an address it is a mailing list for its members", Access: Admin,
			Request: directory.GroupInput{}, Response: directory.GroupView{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in directory.GroupInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return dir.CreateGroup(r.Context(), id.TenantID, &id.UserID, in, a.meta(r))
			}},
		{Method: "PUT", Path: "/admin/groups/{id}", Summary: "Change a group's name, address and who may post", Access: Admin,
			Request: directory.GroupInput{}, Response: directory.GroupView{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				gid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in directory.GroupInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return dir.UpdateGroup(r.Context(), id.TenantID, &id.UserID, gid, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/groups/{id}", Summary: "Delete a group", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				gid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, dir.DeleteGroup(r.Context(), id.TenantID, &id.UserID, gid, a.meta(r))
			}},
		{Method: "PUT", Path: "/groups/{id}/members/{user_id}", Summary: "Add someone to a group, or change their role (admins and the group's managers)", Access: Authenticated,
			Request: groupMemberBody{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				gid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				uid, err := pathID(r, "user_id")
				if err != nil {
					return nil, err
				}
				var in groupMemberBody
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return nil, dir.SetGroupMember(r.Context(), id, gid, uid, in.Role, a.meta(r))
			}},
		{Method: "DELETE", Path: "/groups/{id}/members/{user_id}", Summary: "Take someone out of a group (admins, the group's managers, or the person themselves)", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				gid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				uid, err := pathID(r, "user_id")
				if err != nil {
					return nil, err
				}
				return nil, dir.RemoveGroupMember(r.Context(), id, gid, uid, a.meta(r))
			}},
		{Method: "GET", Path: "/mail/mailboxes/{id}/delegates", Summary: "Who may use one of your personal mailboxes", Access: Authenticated, Response: []directory.Delegate{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return dir.Delegates(r.Context(), id, mb)
			}},
		{Method: "POST", Path: "/mail/mailboxes/{id}/delegates", Summary: "Let someone in the workspace read (read) or also organise and send from (write) your personal mailbox; their mail carries a Sender field naming them", Access: Authenticated,
			Request: directory.DelegateInput{}, Response: directory.Delegate{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in directory.DelegateInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return dir.SetDelegate(r.Context(), id, mb, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/mail/mailboxes/{id}/delegates/{user_id}", Summary: "Take a delegate's access away (the owner), or give it up (the delegate)", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				uid, err := pathID(r, "user_id")
				if err != nil {
					return nil, err
				}
				return nil, dir.RemoveDelegate(r.Context(), id, mb, uid, a.meta(r))
			}},
		{Method: "GET", Path: "/people", Summary: "The workspace's people, for choosing whom to share with", Access: Authenticated, Response: []directory.Person{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return dir.People(r.Context(), id)
			}},
	}
}
