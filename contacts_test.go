package main

import (
	"strings"
	"testing"
)

func TestStoreContacts(t *testing.T) {
	s := newTestStore(t)
	phone, err := s.AddContact("主号", "138 0013 8000", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Contacts(); len(got) != 1 || got[0].ID != phone.ID {
		t.Fatalf("contacts = %#v", got)
	}
	if _, err := s.AddContact("重复手机号", "13800138000", ""); err == nil {
		t.Fatal("duplicate phone accepted")
	}

	mail, err := s.AddContact("", "", "Me@Example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddContact("", "", "me@example.com"); err == nil {
		t.Fatal("duplicate email accepted")
	}
	if _, err := s.AddContact("什么都没有", "", ""); err == nil {
		t.Fatal("empty contact accepted")
	}
	if _, err := s.AddContact("坏手机号", "12ab", ""); err == nil {
		t.Fatal("invalid phone accepted")
	}
	if _, err := s.AddContact("坏邮箱", "", "not-an-email"); err == nil {
		t.Fatal("invalid email accepted")
	}

	updated, err := s.UpdateContact(phone.ID, "主力号", "13800138000", "main@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "主力号" || updated.Email != "main@example.com" {
		t.Fatalf("updated contact = %#v", updated)
	}
	if _, err := s.UpdateContact(mail.ID, "", "", "MAIN@example.com"); err == nil {
		t.Fatal("update should reject a duplicate email")
	}
}

func TestRemoveContactClearsAccountLinks(t *testing.T) {
	s := newTestStore(t)
	contact, err := s.AddContact("主号", "13800138000", "")
	if err != nil {
		t.Fatal(err)
	}
	svc := &AccountService{Store: s}
	acc, err := svc.Create("", PlatformDoubao, contact.ID)
	if err != nil {
		t.Fatal(err)
	}
	if acc.ContactID != contact.ID {
		t.Fatalf("account contactID = %q", acc.ContactID)
	}
	if !strings.Contains(acc.Name, "豆包") {
		t.Fatalf("fallback alias = %q", acc.Name)
	}

	updated, err := s.RemoveContact(contact.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated) != 1 {
		t.Fatalf("updated accounts = %d, want 1", len(updated))
	}
	got, _ := s.Get(acc.ID)
	if got.ContactID != "" {
		t.Fatalf("removed contact still linked: %q", got.ContactID)
	}
	if len(s.Contacts()) != 0 {
		t.Fatal("contact was not removed")
	}
}
