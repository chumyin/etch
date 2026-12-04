//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"

	"github.com/ekesti/etch/internal/os/driver"
)

const (
	secretDest         = "org.freedesktop.secrets"
	secretServicePath  = dbus.ObjectPath("/org/freedesktop/secrets")
	secretDefaultAlias = dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")
	secretServiceIface = "org.freedesktop.Secret.Service"
	secretCollIface    = "org.freedesktop.Secret.Collection"
	secretItemIface    = "org.freedesktop.Secret.Item"
	secretSessionIface = "org.freedesktop.Secret.Session"
	secretPromptIface  = "org.freedesktop.Secret.Prompt"
)

// secretPayload matches org.freedesktop.Secret.Secret wire struct (oayays).
type secretPayload struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

type noStoreError struct{ err error }

func (e noStoreError) Error() string   { return "no credential store: " + e.err.Error() }
func (e noStoreError) Unwrap() []error { return []error{driver.ErrUnsupported, e.err} }

func classifySecretErr(err error) error {
	if err == nil {
		return nil
	}
	var derr dbus.Error
	if errors.As(err, &derr) {
		switch derr.Name {
		case "org.freedesktop.DBus.Error.ServiceUnknown",
			"org.freedesktop.DBus.Error.NameHasNoOwner",
			"org.freedesktop.DBus.Error.NoServer",
			"org.freedesktop.DBus.Error.Spawn.ServiceNotFound":
			return noStoreError{err: err}
		}
	}
	msg := err.Error()
	if strings.Contains(msg, "org.freedesktop.DBus.Error.ServiceUnknown") ||
		strings.Contains(msg, "org.freedesktop.DBus.Error.NameHasNoOwner") {
		return noStoreError{err: err}
	}
	return fmt.Errorf("secret service: %w", err)
}

// Secrets implements driver.Secrets directly against org.freedesktop.secrets
// over D-Bus without libsecret, GLib, or GIO. It is safe to call from any
// goroutine and before Init.
type Secrets struct {
	mu sync.Mutex
}

var _ driver.Secrets = (*Secrets)(nil)

// NewSecrets creates a pure-Go Secret Service client.
func NewSecrets() *Secrets { return &Secrets{} }

func (s *Secrets) withSession(fn func(conn *dbus.Conn, session dbus.ObjectPath) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return noStoreError{err: fmt.Errorf("no session bus: %w", err)}
	}
	defer func() { _ = conn.Close() }()

	var (
		out     dbus.Variant
		session dbus.ObjectPath
	)
	err = conn.Object(secretDest, secretServicePath).Call(
		secretServiceIface+".OpenSession", 0, "plain", dbus.MakeVariant(""),
	).Store(&out, &session)
	if err != nil {
		return classifySecretErr(err)
	}
	defer func() {
		_ = conn.Object(secretDest, session).Call(secretSessionIface+".Close", 0).Err
	}()

	return fn(conn, session)
}

func unlockObjects(conn *dbus.Conn, objs []dbus.ObjectPath) error {
	if len(objs) == 0 {
		return nil
	}
	var (
		unlocked []dbus.ObjectPath
		prompt   dbus.ObjectPath
	)
	err := conn.Object(secretDest, secretServicePath).Call(
		secretServiceIface+".Unlock", 0, objs,
	).Store(&unlocked, &prompt)
	if err != nil {
		return classifySecretErr(err)
	}
	if prompt == "" || prompt == "/" {
		return nil
	}
	return waitSecretPrompt(conn, prompt)
}

func waitSecretPrompt(conn *dbus.Conn, prompt dbus.ObjectPath) error {
	ch := make(chan *dbus.Signal, 4)
	conn.Signal(ch)
	defer conn.RemoveSignal(ch)

	opts := []dbus.MatchOption{
		dbus.WithMatchObjectPath(prompt),
		dbus.WithMatchInterface(secretPromptIface),
		dbus.WithMatchMember("Completed"),
	}
	if err := conn.AddMatchSignal(opts...); err != nil {
		return fmt.Errorf("secret service: prompt match: %w", err)
	}
	defer func() { _ = conn.RemoveMatchSignal(opts...) }()

	if err := conn.Object(secretDest, prompt).Call(secretPromptIface+".Prompt", 0, "").Err; err != nil {
		return classifySecretErr(err)
	}
	for sig := range ch {
		if sig == nil || sig.Path != prompt || sig.Name != secretPromptIface+".Completed" {
			continue
		}
		if len(sig.Body) > 0 {
			if dismissed, ok := toBool(sig.Body[0]); ok && dismissed {
				return fmt.Errorf("secret service: prompt dismissed by user")
			}
		}
		return nil
	}
	return fmt.Errorf("secret service: prompt connection closed")
}

func secretAttrs(service, account string) map[string]string {
	return map[string]string{
		"xdg:schema": "org.freedesktop.Secret.Generic",
		"service":    service,
		"account":    account,
	}
}

func searchSecretItems(conn *dbus.Conn, service, account string) (unlocked, locked []dbus.ObjectPath, err error) {
	// Match by service+account (matching keytar/libsecret schema queries).
	attrs := map[string]string{
		"service": service,
		"account": account,
	}
	err = conn.Object(secretDest, secretServicePath).Call(
		secretServiceIface+".SearchItems", 0, attrs,
	).Store(&unlocked, &locked)
	if err != nil {
		return nil, nil, classifySecretErr(err)
	}
	return unlocked, locked, nil
}

// SetSecret stores or replaces the secret for (service, account) in the
// default Secret Service collection.
func (s *Secrets) SetSecret(service, account string, secret []byte) error {
	return s.withSession(func(conn *dbus.Conn, session dbus.ObjectPath) error {
		if err := unlockObjects(conn, []dbus.ObjectPath{secretDefaultAlias}); err != nil {
			return err
		}
		props := map[string]dbus.Variant{
			secretItemIface + ".Label":      dbus.MakeVariant(service + "/" + account),
			secretItemIface + ".Attributes": dbus.MakeVariant(secretAttrs(service, account)),
		}
		payload := secretPayload{
			Session:     session,
			Parameters:  []byte{},
			Value:       append([]byte(nil), secret...),
			ContentType: "application/octet-stream",
		}
		var (
			item   dbus.ObjectPath
			prompt dbus.ObjectPath
		)
		err := conn.Object(secretDest, secretDefaultAlias).Call(
			secretCollIface+".CreateItem", 0, props, payload, true,
		).Store(&item, &prompt)
		if err != nil {
			return classifySecretErr(err)
		}
		if prompt != "" && prompt != "/" {
			if err := waitSecretPrompt(conn, prompt); err != nil {
				return err
			}
		}
		return nil
	})
}

// Secret looks up the secret for (service, account). Returns
// driver.ErrSecretNotFound if absent.
func (s *Secrets) Secret(service, account string) ([]byte, error) {
	var out []byte
	err := s.withSession(func(conn *dbus.Conn, session dbus.ObjectPath) error {
		unlocked, locked, err := searchSecretItems(conn, service, account)
		if err != nil {
			return err
		}
		var target dbus.ObjectPath
		switch {
		case len(unlocked) > 0:
			target = unlocked[0]
		case len(locked) > 0:
			if err := unlockObjects(conn, locked[:1]); err != nil {
				return err
			}
			target = locked[0]
		default:
			return driver.ErrSecretNotFound
		}
		var payload secretPayload
		if err := conn.Object(secretDest, target).Call(
			secretItemIface+".GetSecret", 0, session,
		).Store(&payload); err != nil {
			return classifySecretErr(err)
		}
		out = append([]byte(nil), payload.Value...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteSecret deletes any secrets matching (service, account). Succeeds if
// none exist.
func (s *Secrets) DeleteSecret(service, account string) error {
	return s.withSession(func(conn *dbus.Conn, _ dbus.ObjectPath) error {
		unlocked, locked, err := searchSecretItems(conn, service, account)
		if err != nil {
			return err
		}
		if len(locked) > 0 {
			if err := unlockObjects(conn, locked); err != nil {
				return err
			}
		}
		for _, item := range slices.Concat(unlocked, locked) {
			var prompt dbus.ObjectPath
			err := conn.Object(secretDest, item).Call(secretItemIface+".Delete", 0).Store(&prompt)
			if err != nil {
				return classifySecretErr(err)
			}
			if prompt != "" && prompt != "/" {
				if err := waitSecretPrompt(conn, prompt); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
