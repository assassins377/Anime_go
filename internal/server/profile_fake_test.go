package server

import (
	"context"
	"time"

	"goanime/internal/viewer"
)

func (f *fakeViewers) emailOf(tok string) (string, error) {
	e, ok := f.sessions[tok]
	if !ok || f.disabled[e] {
		return "", viewer.ErrNoSession
	}
	return e, nil
}

func (f *fakeViewers) PublicByCode(_ context.Context, code string) (viewer.PublicProfile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !viewer.ValidPublicID(code) {
		return viewer.PublicProfile{}, viewer.ErrNotFound
	}
	for e, id := range f.profID {
		if id == code && f.profOn[e] && !f.disabled[e] {
			created := f.joined[e]
			if created.IsZero() {
				created = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
			}
			return viewer.PublicProfile{PublicID: id, Nickname: f.nicks[e], Bio: f.bios[e], AvatarKey: f.avKeys[e], CreatedAt: created, FavoritesPublic: f.favPub[e], WatchlistPublic: f.wlPub[e]}, nil
		}
	}
	return viewer.PublicProfile{}, viewer.ErrNotFound
}

func (f *fakeViewers) SessionProfile(_ context.Context, tok string) (viewer.AccountProfile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, err := f.emailOf(tok)
	if err != nil {
		return viewer.AccountProfile{}, err
	}
	return viewer.AccountProfile{PublicID: f.profID[e], Public: f.profOn[e], FavoritesPublic: f.favPub[e], WatchlistPublic: f.wlPub[e], Nickname: f.nicks[e], Bio: f.bios[e], AvatarKey: f.avKeys[e],
		AvatarPending: f.avPend[e] != "", AvatarRejectReason: f.avWhy[e]}, nil
}

func (f *fakeViewers) SetProfilePublic(_ context.Context, tok string, on bool) (viewer.AccountProfile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, err := f.emailOf(tok)
	if err != nil {
		return viewer.AccountProfile{}, err
	}
	if f.profID == nil {
		f.profID = map[string]string{}
	}
	if f.profOn == nil {
		f.profOn = map[string]bool{}
	}
	if on && f.profID[e] == "" {
		id, err := viewer.NewPublicID()
		if err != nil {
			return viewer.AccountProfile{}, err
		}
		f.profID[e] = id
	}
	f.profOn[e] = on
	return viewer.AccountProfile{PublicID: f.profID[e], Public: on, FavoritesPublic: f.favPub[e], WatchlistPublic: f.wlPub[e], Nickname: f.nicks[e], Bio: f.bios[e], AvatarKey: f.avKeys[e]}, nil
}

func (f *fakeViewers) SetBio(_ context.Context, tok, bio string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, err := f.emailOf(tok)
	if err != nil {
		return err
	}
	n, err := viewer.NormalizeBio(bio)
	if err != nil {
		return err
	}
	if f.bios == nil {
		f.bios = map[string]string{}
	}
	f.bios[e] = n
	return nil
}

func (f *fakeViewers) SubmitAvatar(_ context.Context, tok, key string, premod bool) (viewer.AvatarChange, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, err := f.emailOf(tok)
	if err != nil {
		return viewer.AvatarChange{}, err
	}
	if !viewer.ValidPublicID(key) {
		return viewer.AvatarChange{}, viewer.ErrNotFound
	}
	if f.avKeys == nil {
		f.avKeys = map[string]string{}
	}
	if f.avPend == nil {
		f.avPend = map[string]string{}
	}
	if f.avWhy == nil {
		f.avWhy = map[string]string{}
	}
	ch := viewer.AvatarChange{OldPending: f.avPend[e]}
	delete(f.avWhy, e)
	if premod {
		f.avPend[e] = key
		ch.Pending = true
		return ch, nil
	}
	ch.OldApproved = f.avKeys[e]
	f.avKeys[e] = key
	delete(f.avPend, e)
	return ch, nil
}

func (f *fakeViewers) RemoveAvatar(_ context.Context, tok string) (viewer.AvatarChange, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, err := f.emailOf(tok)
	if err != nil {
		return viewer.AvatarChange{}, err
	}
	ch := viewer.AvatarChange{OldApproved: f.avKeys[e], OldPending: f.avPend[e]}
	delete(f.avKeys, e)
	delete(f.avPend, e)
	delete(f.avWhy, e)
	return ch, nil
}

func (f *fakeViewers) DismissAvatarNotice(_ context.Context, tok string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, err := f.emailOf(tok)
	if err != nil {
		return err
	}
	delete(f.avWhy, e)
	return nil
}

func (f *fakeViewers) PendingAvatars(context.Context) ([]viewer.PendingAvatar, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []viewer.PendingAvatar
	for e, k := range f.avPend {
		if k == "" || f.disabled[e] {
			continue
		}
		out = append(out, viewer.PendingAvatar{UserID: f.ids[e], Nickname: f.nicks[e], Key: k, At: time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC), HasApproved: f.avKeys[e] != ""})
	}
	return out, nil
}

func (f *fakeViewers) emailByID(id int64) string {
	for e, uid := range f.ids {
		if uid == id {
			return e
		}
	}
	return ""
}

func (f *fakeViewers) ApproveAvatar(_ context.Context, a viewer.Actor, id int64, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.emailByID(id)
	if e == "" || f.avPend[e] != key || key == "" {
		return "", viewer.ErrAvatarStale
	}
	old := f.avKeys[e]
	if f.avKeys == nil {
		f.avKeys = map[string]string{}
	}
	f.avKeys[e] = key
	delete(f.avPend, e)
	delete(f.avWhy, e)
	f.avLog = append(f.avLog, a.Name+" approve "+key)
	return old, nil
}

func (f *fakeViewers) RejectAvatar(_ context.Context, a viewer.Actor, id int64, key, reason string) error {
	why, err := viewer.NormalizeAvatarReason(reason)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.emailByID(id)
	if e == "" || f.avPend[e] != key || key == "" {
		return viewer.ErrAvatarStale
	}
	delete(f.avPend, e)
	if f.avWhy == nil {
		f.avWhy = map[string]string{}
	}
	f.avWhy[e] = why
	f.avLog = append(f.avLog, a.Name+" reject "+key+" "+why)
	return nil
}

func (f *fakeViewers) RotatePublicID(_ context.Context, tok string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, err := f.emailOf(tok)
	if err != nil {
		return "", err
	}
	id, err := viewer.NewPublicID()
	if err != nil {
		return "", err
	}
	if f.profID == nil {
		f.profID = map[string]string{}
	}
	f.profID[e] = id
	return id, nil
}

func (f *fakeViewers) ListProfiles(context.Context) ([]viewer.ProfileRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []viewer.ProfileRow
	for e, id := range f.ids {
		out = append(out, viewer.ProfileRow{
			ID: id, PublicID: f.profID[e], Public: f.profOn[e], Nickname: f.nicks[e],
			HasBio: f.bios[e] != "", HasAvatar: f.avKeys[e] != "", Disabled: f.disabled[e],
		})
	}
	return out, nil
}

func (f *fakeViewers) ClearProfileField(_ context.Context, a viewer.Actor, id int64, field string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var email string
	for e, uid := range f.ids {
		if uid == id {
			email = e
			break
		}
	}
	if email == "" {
		return "", viewer.ErrNotFound
	}
	old := ""
	switch field {
	case "name":
		if f.nicks != nil {
			f.nicks[email] = ""
		}
	case "bio":
		if f.bios != nil {
			f.bios[email] = ""
		}
	case "avatar":
		if f.avKeys != nil {
			old = f.avKeys[email]
			f.avKeys[email] = ""
		}
	default:
		return "", viewer.ErrProfileField
	}
	f.clears = append(f.clears, a.Name+" "+field)
	return old, nil
}

func (f *fakeViewers) setProfile(email, code, bio, avatar string, pub bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.profID == nil {
		f.profID = map[string]string{}
	}
	if f.profOn == nil {
		f.profOn = map[string]bool{}
	}
	if f.bios == nil {
		f.bios = map[string]string{}
	}
	if f.avKeys == nil {
		f.avKeys = map[string]string{}
	}
	f.profID[email] = code
	f.profOn[email] = pub
	f.bios[email] = bio
	f.avKeys[email] = avatar
}
