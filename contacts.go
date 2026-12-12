package main

import (
	"errors"
	"strings"
)

// ContactService manages the local identity book: phone / email records that
// can be shared by accounts across platforms.
type ContactService struct {
	Store *Store
}

// List returns all contacts.
func (c *ContactService) List() []Contact {
	return c.Store.Contacts()
}

// Create adds a contact. At least one of phone or email is required.
func (c *ContactService) Create(name, phone, email string) (Contact, error) {
	contact, err := c.Store.AddContact(name, phone, email)
	if err != nil {
		return Contact{}, err
	}
	emitNotify("身份已添加：" + contactLabel(contact))
	return contact, nil
}

// Update changes a contact's label, phone or email.
func (c *ContactService) Update(id, name, phone, email string) (Contact, error) {
	contact, err := c.Store.UpdateContact(id, name, phone, email)
	if err != nil {
		return Contact{}, err
	}
	emitNotify("身份已更新：" + contactLabel(contact))
	return contact, nil
}

// Delete removes a contact while keeping its accounts; their ContactID is
// cleared.
func (c *ContactService) Delete(id string) error {
	updated, err := c.Store.RemoveContact(id)
	if err != nil {
		return err
	}
	for _, acc := range updated {
		emitAccount(acc)
	}
	emitNotify("身份已删除，关联账号已保留")
	return nil
}

// SetContact links an account to a contact. An empty contactID clears it.
func (a *AccountService) SetContact(id, contactID string) (Account, error) {
	acc, ok := a.Store.Get(id)
	if !ok {
		return Account{}, errors.New("账号不存在")
	}
	if contactID != "" {
		if _, ok := a.Store.GetContact(contactID); !ok {
			return Account{}, errors.New("关联身份不存在")
		}
	}
	acc.ContactID = contactID
	acc, err := a.Store.Update(acc)
	if err != nil {
		return Account{}, err
	}
	emitAccount(acc)
	return acc, nil
}

// contactLabel is the display fallback for contacts without a custom name.
func contactLabel(c Contact) string {
	if name := strings.TrimSpace(c.Name); name != "" {
		return name
	}
	if masked := maskPhone(c.Phone); masked != "" {
		return masked
	}
	if masked := maskEmail(c.Email); masked != "" {
		return masked
	}
	return "未命名身份"
}
