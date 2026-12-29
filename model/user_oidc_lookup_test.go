package model

import (
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupUserLookupTest(t *testing.T) *gorm.DB {
	t.Helper()
	origDB := DB
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&User{}); err != nil {
		t.Fatalf("migrate user: %v", err)
	}
	DB = db
	t.Cleanup(func() { DB = origDB })
	return db
}

func TestFillUserByOidcIdKeepsRecordNotFound(t *testing.T) {
	db := setupUserLookupTest(t)
	user := User{Username: "alice", OidcId: "oidc-sub-1", AccessToken: "token-1", AffCode: "aff-1"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	missing := User{OidcId: "oidc-sub-missing"}
	if err := missing.FillUserByOidcId(); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing OIDC user: got %v, want gorm.ErrRecordNotFound", err)
	}

	found := User{OidcId: "oidc-sub-1"}
	if err := found.FillUserByOidcId(); err != nil {
		t.Fatalf("existing OIDC user: %v", err)
	}
	if found.Id != user.Id || found.Username != "alice" {
		t.Fatalf("existing OIDC user: got id=%d username=%q, want id=%d username=alice", found.Id, found.Username, user.Id)
	}
}

func TestFillUserByUsernameKeepsRecordNotFound(t *testing.T) {
	db := setupUserLookupTest(t)
	user := User{Username: "bob", OidcId: "oidc-sub-2", AccessToken: "token-2", AffCode: "aff-2"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	missing := User{Username: "nobody"}
	if err := missing.FillUserByUsername(); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing username: got %v, want gorm.ErrRecordNotFound", err)
	}

	found := User{Username: "bob"}
	if err := found.FillUserByUsername(); err != nil {
		t.Fatalf("existing username: %v", err)
	}
	if found.Id != user.Id || found.OidcId != "oidc-sub-2" {
		t.Fatalf("existing username: got id=%d oidc_id=%q, want id=%d oidc_id=oidc-sub-2", found.Id, found.OidcId, user.Id)
	}
}
