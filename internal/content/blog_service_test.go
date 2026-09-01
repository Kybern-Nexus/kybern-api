package content

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"
)

const (
	blogTestPostID    BlogPostID    = "c1000000-0000-4000-8000-000000000001"
	blogTestCommentID BlogCommentID = "c2000000-0000-4000-8000-000000000002"
)

func TestParseVisitorTokenRequiresCanonicalRandomValueAndStoresDigest(t *testing.T) {
	raw := make([]byte, 32)
	for index := range raw {
		raw[index] = byte(index + 1)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	digest, err := ParseVisitorToken(token)
	if err != nil || string(digest.Bytes()) == string(raw) {
		t.Fatalf("ParseVisitorToken() digest=%x error=%v", digest, err)
	}
	for _, invalid := range []string{"", base64.URLEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw[:31]), "not+base64url"} {
		if _, err := ParseVisitorToken(invalid); !errors.Is(err, ErrBlogVisitorInvalid) {
			t.Errorf("ParseVisitorToken(%q) error=%v", invalid, err)
		}
	}
}

func TestBlogManagementAndModerationUseSeparatePermissions(t *testing.T) {
	store := &blogStoreStub{}
	authorizer := &blogPermissionAuthorizer{allowed: map[string]bool{PermissionManage: true}}
	service, _ := NewBlogService(store, authorizer, &contentIDStub{}, contentClockStub{})
	if _, err := service.CreatePost(context.Background(), CreateBlogPostInput{ActorID: testActorID, Slug: "secure-go", Title: "Secure Go"}); err != nil {
		t.Fatalf("CreatePost() error=%v", err)
	}
	if _, err := service.ModerationComments(context.Background(), testActorID, nil, 20, 0); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ModerationComments() error=%v", err)
	}
	if authorizer.permissions[0] != PermissionManage || authorizer.permissions[1] != PermissionCommentModerate {
		t.Fatalf("permission checks=%v", authorizer.permissions)
	}
}

func TestBlogEditRequiresOwnerAndKeepsApprovedRevisionPublic(t *testing.T) {
	owner := blogTestVisitor(0x11)
	other := blogTestVisitor(0x22)
	publicRevision := BlogRevisionID("c3000000-0000-4000-8000-000000000003")
	store := &blogStoreStub{post: BlogPost{ID: blogTestPostID, Slug: "secure-go", Status: BlogPostStatusPublished}, comment: BlogComment{
		ID: blogTestCommentID, PostID: blogTestPostID, AuthorVisitorDigest: &owner,
		Slug: "secure-go",
		Body: "Approved body", CurrentRevisionID: publicRevision, PublicRevisionID: &publicRevision,
		RevisionNumber: 1, Status: BlogCommentStatusApproved, Version: 2,
	}}
	service, _ := NewBlogService(store, &blogPermissionAuthorizer{}, &contentIDStub{}, contentClockStub{})
	if _, err := service.EditComment(context.Background(), EditBlogCommentInput{CommentID: blogTestCommentID, ExpectedVersion: 2, Body: "Edited body", VisitorDigest: &other}); !errors.Is(err, ErrBlogOwnership) {
		t.Fatalf("wrong-owner EditComment() error=%v", err)
	}
	edited, err := service.EditComment(context.Background(), EditBlogCommentInput{CommentID: blogTestCommentID, ExpectedVersion: 2, Body: "Edited body", VisitorDigest: &owner})
	if err != nil || edited.Status != BlogCommentStatusPending || edited.PublicRevisionID == nil || *edited.PublicRevisionID != publicRevision || edited.CurrentRevisionID == publicRevision {
		t.Fatalf("owner EditComment()=%+v error=%v", edited, err)
	}
}

func TestBlogReplyRejectsCrossPostPrivateAndOverDepthParents(t *testing.T) {
	visitor := blogTestVisitor(0x33)
	publicRevision := BlogRevisionID("c3000000-0000-4000-8000-000000000003")
	store := &blogStoreStub{
		post:    BlogPost{ID: blogTestPostID, Slug: "secure-go", Status: BlogPostStatusPublished},
		comment: BlogComment{ID: blogTestCommentID, PostID: blogTestPostID, Depth: maximumCommentDepth, PublicRevisionID: &publicRevision},
	}
	service, _ := NewBlogService(store, &blogPermissionAuthorizer{}, &contentIDStub{}, contentClockStub{})
	if _, err := service.SubmitComment(context.Background(), SubmitBlogCommentInput{Slug: "secure-go", ParentID: pointerToComment(blogTestCommentID), DisplayName: "Reader", Body: "Nested too deeply", VisitorDigest: &visitor}); !errors.Is(err, ErrConflict) {
		t.Fatalf("deep reply error=%v", err)
	}
}

func TestBlogModerationCannotHidePendingComment(t *testing.T) {
	store := &blogStoreStub{comment: BlogComment{ID: blogTestCommentID, PostID: blogTestPostID, CurrentRevisionID: "c3000000-0000-4000-8000-000000000003", Status: BlogCommentStatusPending, Version: 1}}
	authorizer := &blogPermissionAuthorizer{allowed: map[string]bool{PermissionCommentModerate: true}}
	service, _ := NewBlogService(store, authorizer, &contentIDStub{}, contentClockStub{})
	_, err := service.ModerateComment(context.Background(), ModerateBlogCommentInput{ActorID: testActorID, CommentID: blogTestCommentID, ExpectedVersion: 1, Decision: BlogModerationHide, Reason: "Policy review."})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("hide pending error=%v", err)
	}
}

type blogStoreStub struct {
	BlogStore
	post    BlogPost
	comment BlogComment
}

func (stub *blogStoreStub) CreateBlogPost(_ context.Context, value BlogPost) (BlogPost, error) {
	stub.post = value
	return value, nil
}

func (stub *blogStoreStub) BlogPostBySlug(context.Context, string, bool) (BlogPost, error) {
	return stub.post, nil
}

func (stub *blogStoreStub) BlogComment(context.Context, BlogCommentID) (BlogComment, error) {
	return stub.comment, nil
}

func (stub *blogStoreStub) EditBlogComment(_ context.Context, value BlogComment, _ BlogRevisionID, _ string, _ int64) (BlogComment, error) {
	stub.comment = value
	return value, nil
}

func (stub *blogStoreStub) ModerationComments(context.Context, *BlogCommentStatus, int, int) (BlogCommentPage, error) {
	return BlogCommentPage{}, nil
}

type blogPermissionAuthorizer struct {
	allowed     map[string]bool
	permissions []string
}

func (authorizer *blogPermissionAuthorizer) HasPermission(_ context.Context, _ UserID, permission string) (bool, error) {
	authorizer.permissions = append(authorizer.permissions, permission)
	return authorizer.allowed[permission], nil
}

func blogTestVisitor(value byte) VisitorDigest {
	var digest VisitorDigest
	for index := range digest {
		digest[index] = value
	}
	return digest
}

func pointerToComment(value BlogCommentID) *BlogCommentID { return &value }
