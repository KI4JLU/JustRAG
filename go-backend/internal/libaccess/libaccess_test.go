package libaccess_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/libaccess"
	"github.com/justrag/go-backend/internal/userfiles"
)

const (
	kbID    = "11111111-1111-1111-1111-111111111111"
	kbOther = "77777777-7777-7777-7777-777777777777"
	fileID  = "22222222-2222-2222-2222-222222222222"
	owner   = "33333333-3333-3333-3333-333333333333"
	other   = "44444444-4444-4444-4444-444444444444"
	libID   = "88888888-8888-8888-8888-888888888888"
	chatID  = "99999999-9999-9999-9999-999999999999"
)

// fakeKBs keys KBs and memberships by KB id.
type fakeKBs struct {
	kbs     map[string]*kbaccess.KnowledgeBase
	members map[string]map[string]string // kb id → user id → role
}

func (f *fakeKBs) GetKBByID(_ context.Context, id string) (*kbaccess.KnowledgeBase, error) {
	return f.kbs[id], nil
}
func (f *fakeKBs) GetKBRole(_ context.Context, kb, user string) (string, error) {
	return f.members[kb][user], nil
}
func (f *fakeKBs) IsSelfJoined(context.Context, string, string) (bool, error) { return false, nil }

type fakeCopies map[string]string

func (f fakeCopies) KBOfFile(_ context.Context, id string) (string, error) { return f[id], nil }

type fakeLib map[string]*userfiles.UserFile

func (f fakeLib) Get(_ context.Context, ownerID, id string) (*userfiles.UserFile, error) {
	if uf, ok := f[id]; ok && uf.OwnerUserID == ownerID {
		cp := *uf
		cp.KBs = append([]userfiles.KBLink(nil), uf.KBs...)
		return &cp, nil
	}
	return nil, userfiles.ErrNotFound
}

// Oracle: kbaccess.EffectiveRole + CapabilitiesFor, the one ladder. For every
// combination of visibility and publication, source flags (list and read
// apart), system role, membership and preview role, the tool decision for a
// topic copy equals seeSources (list) / previewSources (read) of the real
// ladder lowered by StoredPreviewRole, and returns the copy's KB id; a
// refusal is ErrNotFound.
func TestTopicCopyAgreesWithEffectiveRole(t *testing.T) {
	ctx := context.Background()
	flagSets := []kbaccess.SourcePermissions{
		{},
		{ViewerSeeSources: true},
		{ViewerSeeSources: true, ViewerPreviewSources: true, EditorSeeSources: true},
		{EditorSeeSources: true, EditorPreviewSources: true},
	}
	type vis struct{ public, published bool }
	for _, v := range []vis{{false, false}, {true, false}, {true, true}} {
		for fi, flags := range flagSets {
			for _, sys := range []string{auth.RoleUser, auth.RoleAdmin, auth.RoleSuperAdmin} {
				for _, member := range []string{"", kbaccess.RoleView, kbaccess.RoleEdit, kbaccess.RoleAdmin} {
					for _, preview := range []string{"", kbaccess.RoleView} {
						kb := &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: v.public, IsPublished: v.published, Sources: flags}
						if !v.public {
							o := owner
							kb.UserID = &o
						}
						// A second KB, closed to the caller, to catch a store
						// that ignores the id.
						closed := &kbaccess.KnowledgeBase{ID: kbOther}
						r := libaccess.New(fakeLib{}, &fakeKBs{
							kbs:     map[string]*kbaccess.KnowledgeBase{kbID: kb, kbOther: closed},
							members: map[string]map[string]string{kbID: {other: member}},
						}, fakeCopies{fileID: kbID})
						caps := kbaccess.CapabilitiesFor(kb, kbaccess.StoredPreviewRole(kbaccess.EffectiveRole(kb, sys, member), preview))
						for need, want := range map[libaccess.Need]bool{libaccess.List: caps.SeeSources, libaccess.Read: caps.PreviewSources} {
							name := fmt.Sprintf("vis=%+v flags=%d sys=%s member=%q preview=%q need=%d", v, fi, sys, member, preview, need)
							got, err := r.TopicCopy(ctx, libaccess.Caller{UserID: other, SysRole: sys, PreviewRole: preview}, fileID, need)
							if (err == nil) != want {
								t.Errorf("%s: allowed=%v, want %v (err %v)", name, err == nil, want, err)
							}
							if err == nil && got != kbID {
								t.Errorf("%s: kb = %q, want %q", name, got, kbID)
							}
							if err != nil && !errors.Is(err, libaccess.ErrNotFound) {
								t.Errorf("%s: err = %v, want ErrNotFound", name, err)
							}
						}
					}
				}
			}
		}
	}
}

func resolver() *libaccess.Resolver {
	o := owner
	open := &kbaccess.KnowledgeBase{ID: kbID, UserID: &o, Sources: kbaccess.SourcePermissions{ViewerSeeSources: true}}
	hidden := &kbaccess.KnowledgeBase{ID: kbOther, UserID: &o}
	return libaccess.New(
		fakeLib{
			libID:  {ID: libID, OwnerUserID: other, Scope: userfiles.ScopeLibrary, KBs: []userfiles.KBLink{{KBID: kbID, FileID: fileID}, {KBID: kbOther, FileID: "x"}}},
			chatID: {ID: chatID, OwnerUserID: other, Scope: userfiles.ScopeChat},
		},
		&fakeKBs{
			kbs:     map[string]*kbaccess.KnowledgeBase{kbID: open, kbOther: hidden},
			members: map[string]map[string]string{kbID: {owner: kbaccess.RoleOwner, other: kbaccess.RoleView}, kbOther: {owner: kbaccess.RoleOwner}},
		},
		fakeCopies{fileID: kbID, "55555555-5555-5555-5555-555555555555": "66666666-6666-6666-6666-666666666666"},
	)
}

// Oracle: Atlas#247 acceptance and review — another user's library file, a
// chat attachment, a missing copy, a copy whose topic is gone and a
// malformed id are not found; the owner's file lists only the topics the
// owner may still see; a preview chat sees no more than its preview role;
// search keeps only the topics the caller may list, once each.
func TestResolverRefusals(t *testing.T) {
	ctx := context.Background()
	r := resolver()
	if _, err := r.LibraryFile(ctx, libaccess.Caller{UserID: owner}, libID); !errors.Is(err, libaccess.ErrNotFound) {
		t.Errorf("another user's library file: err = %v, want ErrNotFound", err)
	}
	if _, err := r.LibraryFile(ctx, libaccess.Caller{UserID: other}, chatID); !errors.Is(err, libaccess.ErrNotFound) {
		t.Errorf("chat attachment: err = %v, want ErrNotFound", err)
	}
	uf, err := r.LibraryFile(ctx, libaccess.Caller{UserID: other}, "urn:uuid:"+libID)
	if err != nil {
		t.Fatalf("own library file by urn: %v", err)
	}
	if len(uf.KBs) != 1 || uf.KBs[0].KBID != kbID {
		t.Errorf("topic links = %+v, want only the visible topic", uf.KBs)
	}
	for _, id := range []string{"55555555-5555-5555-5555-555555555555", "12121212-1212-1212-1212-121212121212", "not-a-uuid"} {
		if _, err := r.TopicCopy(ctx, libaccess.Caller{UserID: owner}, id, libaccess.List); !errors.Is(err, libaccess.ErrNotFound) {
			t.Errorf("copy %q: err = %v, want ErrNotFound", id, err)
		}
	}
	if _, err := r.TopicCopy(ctx, libaccess.Caller{UserID: owner, PreviewRole: kbaccess.RoleView}, fileID, libaccess.Read); !errors.Is(err, libaccess.ErrNotFound) {
		t.Errorf("read in a viewer preview: err = %v, want ErrNotFound", err)
	}
	if _, err := r.TopicCopy(ctx, libaccess.Caller{UserID: owner}, "urn:uuid:"+fileID, libaccess.Read); err != nil {
		t.Errorf("owner read by urn: %v", err)
	}
	got, err := r.SearchableKBs(ctx, libaccess.Caller{UserID: other}, []string{kbID, kbID, kbOther, "bad"})
	if err != nil || len(got) != 1 || got[0] != kbID {
		t.Errorf("viewer's searchable topics = %v, %v; want [%s]", got, err, kbID)
	}
}
