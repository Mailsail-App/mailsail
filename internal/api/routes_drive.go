package api

import (
	"context"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/drive"
	"github.com/mailsail-app/mailsail/internal/mail/reader"
)

// responded is returned by handlers that wrote the response themselves
// (file downloads).
type responded struct{}

type (
	shareUnlock struct {
		Password string `json:"password"`
	}
	shareKey struct {
		// Key opens a password-protected link; pass it as ?key=.
		Key string `json:"key"`
	}
)

// attachments adapts the mail reader to what the drive needs.
type attachments struct{ r *reader.Service }

func (a attachments) OpenAttachment(ctx context.Context, id *auth.Identity, in drive.SaveAttachmentInput) (string, string, int64, io.ReadCloser, error) {
	if in.AttachmentID == uuid.Nil && (in.EmailID == uuid.Nil || in.BlobID == uuid.Nil) {
		return "", "", 0, nil, apperr.Invalid("invalid_attachment", "Name the attachment, or its email and blob.")
	}
	v, rc, err := a.r.OpenAttachment(ctx, id, in.AttachmentID, in.EmailID, in.BlobID)
	return v.Filename, v.ContentType, v.Size, rc, err
}

// optionalID reads a UUID query parameter; empty means none.
func optionalID(r *http.Request, name string) (*uuid.UUID, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return nil, nil
	}
	v, err := uuid.Parse(s)
	if err != nil {
		return nil, apperr.ErrNotFound
	}
	return &v, nil
}

// driveRoutes are the drive and its share links (M7).
func (a *app) driveRoutes() []Route {
	d := a.d.Drive
	withID := func(fn func(r *http.Request, id *auth.Identity, itemID uuid.UUID) (any, error)) func(http.ResponseWriter, *http.Request, *auth.Identity) (any, error) {
		return func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
			itemID, err := pathID(r, "id")
			if err != nil {
				return nil, err
			}
			return fn(r, id, itemID)
		}
	}
	return []Route{
		{Method: "GET", Path: "/drive/items", Summary: "A folder's contents and its path (?parent=ID; none for the top of the drive)", Access: Authenticated, Response: drive.Listing{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				parent, err := optionalID(r, "parent")
				if err != nil {
					return nil, err
				}
				return d.List(r.Context(), id, parent)
			}},
		{Method: "GET", Path: "/drive/shared", Summary: "Files and folders others shared with you or a group of yours, newest first", Access: Authenticated, Response: []drive.Item{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return d.SharedWithMe(r.Context(), id)
			}},
		{Method: "GET", Path: "/drive/items/{id}/access", Summary: "Who in the workspace an item is shared with (its owner and editors)", Access: Authenticated, Response: []drive.Grant{},
			Handle: withID(func(r *http.Request, id *auth.Identity, itemID uuid.UUID) (any, error) {
				return d.Access(r.Context(), id, itemID)
			})},
		{Method: "POST", Path: "/drive/items/{id}/access", Summary: "Share an item and what it holds with a person or a group, for viewing or editing; again to change the role", Access: Authenticated,
			Request: drive.GrantInput{}, Response: drive.Grant{},
			Handle: withID(func(r *http.Request, id *auth.Identity, itemID uuid.UUID) (any, error) {
				var in drive.GrantInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return d.ShareWith(r.Context(), id, itemID, in, a.meta(r))
			})},
		{Method: "DELETE", Path: "/drive/items/{id}/access/{grant}", Summary: "Stop sharing an item with a person or group (or leave something shared with you)", Access: Authenticated,
			Handle: withID(func(r *http.Request, id *auth.Identity, itemID uuid.UUID) (any, error) {
				grantID, err := pathID(r, "grant")
				if err != nil {
					return nil, err
				}
				return nil, d.Unshare(r.Context(), id, itemID, grantID, a.meta(r))
			})},
		{Method: "GET", Path: "/drive/items/{id}", Summary: "One file or folder", Access: Authenticated, Response: drive.Item{},
			Handle: withID(func(r *http.Request, id *auth.Identity, itemID uuid.UUID) (any, error) {
				return d.Get(r.Context(), id, itemID)
			})},
		{Method: "PATCH", Path: "/drive/items/{id}", Summary: "Rename or move a file or folder", Access: Authenticated, Request: drive.UpdateInput{}, Response: drive.Item{},
			Handle: withID(func(r *http.Request, id *auth.Identity, itemID uuid.UUID) (any, error) {
				var in drive.UpdateInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return d.Update(r.Context(), id, itemID, in)
			})},
		{Method: "DELETE", Path: "/drive/items/{id}", Summary: "Move a file or folder to the trash", Access: Authenticated,
			Handle: withID(func(r *http.Request, id *auth.Identity, itemID uuid.UUID) (any, error) {
				return nil, d.Trash(r.Context(), id, itemID)
			})},
		{Method: "GET", Path: "/drive/items/{id}/download", Summary: "Download a file (supports Range)", Access: Authenticated,
			Handle: func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				itemID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				if err := d.Download(w, r, id, itemID); err != nil {
					return nil, err
				}
				return responded{}, nil
			}},
		{Method: "POST", Path: "/drive/folders", Summary: "Make a folder", Access: Authenticated, Request: drive.FolderInput{}, Response: drive.Item{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in drive.FolderInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return d.CreateFolder(r.Context(), id, in)
			}},
		{Method: "GET", Path: "/drive/search", Summary: "Files and folders whose name contains q, outside the trash", Access: Authenticated, Response: []drive.Item{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return d.Search(r.Context(), id, r.URL.Query().Get("q"))
			}},
		{Method: "GET", Path: "/drive/usage", Summary: "The workspace's storage use and limit", Access: Authenticated, Response: drive.Usage{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return d.Usage(r.Context(), id)
			}},
		{Method: "GET", Path: "/drive/trash", Summary: "Deleted files and folders, kept for 30 days", Access: Authenticated, Response: []drive.Item{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return d.TrashList(r.Context(), id)
			}},
		{Method: "DELETE", Path: "/drive/trash", Summary: "Empty the trash", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return nil, d.EmptyTrash(r.Context(), id)
			}},
		{Method: "POST", Path: "/drive/trash/{id}/restore", Summary: "Restore a file or folder from the trash", Access: Authenticated, Response: drive.Item{},
			Handle: withID(func(r *http.Request, id *auth.Identity, itemID uuid.UUID) (any, error) {
				return d.Restore(r.Context(), id, itemID)
			})},
		{Method: "DELETE", Path: "/drive/trash/{id}", Summary: "Delete a file or folder in the trash for good", Access: Authenticated,
			Handle: withID(func(r *http.Request, id *auth.Identity, itemID uuid.UUID) (any, error) {
				return nil, d.DeleteForever(r.Context(), id, itemID)
			})},
		{Method: "POST", Path: "/drive/uploads", Summary: "Announce a file (up to 5 GB) to upload in parts; refused when the workspace is out of storage", Access: Authenticated,
			Request: drive.UploadInput{}, Response: drive.Upload{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in drive.UploadInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return d.StartUpload(r.Context(), id, in)
			}},
		{Method: "GET", Path: "/drive/uploads/{id}", Summary: "An upload's progress, to resume it", Access: Authenticated, Response: drive.Upload{},
			Handle: withID(func(r *http.Request, id *auth.Identity, uploadID uuid.UUID) (any, error) {
				return d.GetUpload(r.Context(), id, uploadID)
			})},
		{Method: "PUT", Path: "/drive/uploads/{id}/parts/{n}", Summary: "Upload part n (from 0) as application/octet-stream; every part but the last is part_size bytes",
			Access: Authenticated, Response: drive.Upload{}, MaxBody: drive.PartSize + 1,
			Handle: withID(func(r *http.Request, id *auth.Identity, uploadID uuid.UUID) (any, error) {
				n, err := strconv.Atoi(chi.URLParam(r, "n"))
				if err != nil {
					return nil, apperr.ErrNotFound
				}
				return d.UploadPart(r.Context(), id, uploadID, n, r.Body)
			})},
		{Method: "POST", Path: "/drive/uploads/{id}/finish", Summary: "Add the uploaded file to the drive once every part is there", Access: Authenticated, Response: drive.Item{},
			Handle: withID(func(r *http.Request, id *auth.Identity, uploadID uuid.UUID) (any, error) {
				return d.FinishUpload(r.Context(), id, uploadID)
			})},
		{Method: "DELETE", Path: "/drive/uploads/{id}", Summary: "Cancel an upload", Access: Authenticated,
			Handle: withID(func(r *http.Request, id *auth.Identity, uploadID uuid.UUID) (any, error) {
				return nil, d.CancelUpload(r.Context(), id, uploadID)
			})},
		{Method: "POST", Path: "/drive/attachments", Summary: "Save a mail attachment to the drive", Access: Authenticated,
			Request: drive.SaveAttachmentInput{}, Response: drive.Item{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in drive.SaveAttachmentInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return d.SaveAttachment(r.Context(), id, attachments{a.d.Reader}, in)
			}},
		{Method: "GET", Path: "/drive/items/{id}/shares", Summary: "Links to a file or folder", Access: Authenticated, Response: []drive.Share{},
			Handle: withID(func(r *http.Request, id *auth.Identity, itemID uuid.UUID) (any, error) {
				return d.Shares(r.Context(), id, itemID)
			})},
		{Method: "POST", Path: "/drive/items/{id}/shares", Summary: "Make a link, optionally with a password and an expiry; its token is shown once", Access: Authenticated,
			Request: drive.ShareInput{}, Response: drive.ShareCreated{},
			Handle: withID(func(r *http.Request, id *auth.Identity, itemID uuid.UUID) (any, error) {
				var in drive.ShareInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return d.CreateShare(r.Context(), id, itemID, in)
			})},
		{Method: "DELETE", Path: "/drive/shares/{id}", Summary: "Turn a link off", Access: Authenticated,
			Handle: withID(func(r *http.Request, id *auth.Identity, shareID uuid.UUID) (any, error) {
				return nil, d.DeleteShare(r.Context(), id, shareID)
			})},

		// Share links, for anyone with the token. Expired and turned-off
		// links are 404.
		{Method: "GET", Path: "/shares/{token}", Summary: "What a link opens (?folder=ID inside a shared folder, ?key= for a password-protected link)", Access: Public, Response: drive.Shared{},
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				folder, err := optionalID(r, "folder")
				if err != nil {
					return nil, err
				}
				return d.Visit(r.Context(), chi.URLParam(r, "token"), r.URL.Query().Get("key"), folder)
			}},
		{Method: "POST", Path: "/shares/{token}/unlock", Summary: "Enter a link's password; returns the key that opens it", Access: Public,
			Request: shareUnlock{}, Response: shareKey{},
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in shareUnlock
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				key, err := d.Unlock(r.Context(), chi.URLParam(r, "token"), in.Password, clientIP(r, a.d.TrustedProxies))
				if err != nil {
					return nil, err
				}
				return shareKey{Key: key}, nil
			}},
		{Method: "GET", Path: "/shares/{token}/download", Summary: "Download the shared file, or a file in the shared folder (?item=ID); ?key= for a password-protected link", Access: Public,
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				item, err := optionalID(r, "item")
				if err != nil {
					return nil, err
				}
				if err := d.DownloadShared(w, r, chi.URLParam(r, "token"), r.URL.Query().Get("key"), item); err != nil {
					return nil, err
				}
				return responded{}, nil
			}},
	}
}
