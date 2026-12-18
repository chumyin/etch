//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	return fmt.Errorf("secret service: %w", err)
}

func hasSecretPath(p dbus.ObjectPath) bool { return p != "" && p != "/" }

func secretObj(conn *dbus.Conn, path dbus.ObjectPath) dbus.BusObject {
	return conn.Object(secretDest, path)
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
	if err := secretObj(conn, secretServicePath).Call(
		secretServiceIface+".OpenSession", 0, "plain", dbus.MakeVariant(""),
	).Store(&out, &session); err != nil {
		return classifySecretErr(err)
	}
	defer func() {
		_ = secretObj(conn, session).Call(secretSessionIface+".Close", 0).Err
	}()

	return fn(conn, session)
}

func maybeWaitPrompt(conn *dbus.Conn, prompt dbus.ObjectPath) error {
	if !hasSecretPath(prompt) {
		return nil
	}
	return waitSecretPrompt(conn, prompt)
}

func unlockObjects(conn *dbus.Conn, objs []dbus.ObjectPath) error {
	if len(objs) == 0 {
		return nil
	}
	var (
		unlocked []dbus.ObjectPath
		prompt   dbus.ObjectPath
	)
	if err := secretObj(conn, secretServicePath).Call(
		secretServiceIface+".Unlock", 0, objs,
	).Store(&unlocked, &prompt); err != nil {
		return classifySecretErr(err)
	}
	return maybeWaitPrompt(conn, prompt)
}

const secretPromptSignalBuf = 64

func waitSecretPrompt(conn *dbus.Conn, prompt dbus.ObjectPath) error {
	ch := make(chan *dbus.Signal, secretPromptSignalBuf)
	conn.Signal(ch)
	defer conn.RemoveSignal(ch)

	promptOpts := signalFilter{
		Path:   prompt,
		Iface:  secretPromptIface,
		Member: "Completed",
	}.matchOptions()
	if err := conn.AddMatchSignal(promptOpts...); err != nil {
		return fmt.Errorf("secret service: prompt match: %w", err)
	}
	defer func() { _ = conn.RemoveMatchSignal(promptOpts...) }()

	ownerOpts := signalFilter{
		Path:   dbusPath,
		Iface:  dbusDest,
		Member: "NameOwnerChanged",
		Arg0:   secretDest,
	}.matchOptions()
	if err := conn.AddMatchSignal(ownerOpts...); err == nil {
		defer func() { _ = conn.RemoveMatchSignal(ownerOpts...) }()
	}

	if err := secretObj(conn, prompt).Call(secretPromptIface+".Prompt", 0, "").Err; err != nil {
		return classifySecretErr(err)
	}
	return awaitSecretPromptSignal(conn.Context(), ch, prompt)
}

func awaitSecretPromptSignal(ctx context.Context, ch <-chan *dbus.Signal, prompt dbus.ObjectPath) error {
	done := ctx.Done()
	for {
		select {
		case <-done:
			return fmt.Errorf("secret service: prompt connection closed")
		case sig, ok := <-ch:
			if !ok {
				return fmt.Errorf("secret service: prompt connection closed")
			}
			if sig == nil {
				continue
			}
			if name, oldOwner, newOwner, ok := parseNameOwnerChanged(sig); ok {
				if name == secretDest && oldOwner != newOwner {
					return fmt.Errorf("secret service: daemon exited during prompt")
				}
				continue
			}
			if sig.Path != prompt || sig.Name != secretPromptIface+".Completed" {
				continue
			}
			if len(sig.Body) > 0 {
				if dismissed, ok := toBool(sig.Body[0]); ok && dismissed {
					return fmt.Errorf("secret service: prompt dismissed by user")
				}
			}
			return nil
		}
	}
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
	if err := secretObj(conn, secretServicePath).Call(
		secretServiceIface+".SearchItems", 0, attrs,
	).Store(&unlocked, &locked); err != nil {
		return nil, nil, classifySecretErr(err)
	}
	return unlocked, locked, nil
}

func ensureDefaultCollection(conn *dbus.Conn) (dbus.ObjectPath, error) {
	svc := secretObj(conn, secretServicePath)
	var coll dbus.ObjectPath
	if err := svc.Call(secretServiceIface+".ReadAlias", 0, "default").Store(&coll); err != nil {
		return "", classifySecretErr(err)
	}
	if hasSecretPath(coll) {
		return coll, nil
	}
	var (
		created dbus.ObjectPath
		prompt  dbus.ObjectPath
	)
	props := map[string]dbus.Variant{
		secretCollIface + ".Label": dbus.MakeVariant("Default keyring"),
	}
	if err := svc.Call(secretServiceIface+".CreateCollection", 0, props, "default").Store(&created, &prompt); err != nil {
		return "", classifySecretErr(err)
	}
	if err := maybeWaitPrompt(conn, prompt); err != nil {
		return "", err
	}
	if hasSecretPath(created) {
		return created, nil
	}
	return secretDefaultAlias, nil
}

// SetSecret stores or replaces the secret for (service, account) in the
// default Secret Service collection.
func (s *Secrets) SetSecret(service, account string, secret []byte) error {
	return s.withSession(func(conn *dbus.Conn, session dbus.ObjectPath) error {
		coll, err := ensureDefaultCollection(conn)
		if err != nil {
			return err
		}
		if err := unlockObjects(conn, []dbus.ObjectPath{coll}); err != nil {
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
		if err := secretObj(conn, coll).Call(
			secretCollIface+".CreateItem", 0, props, payload, true,
		).Store(&item, &prompt); err != nil {
			return classifySecretErr(err)
		}
		return maybeWaitPrompt(conn, prompt)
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
		if err := secretObj(conn, target).Call(
			secretItemIface+".GetSecret", 0, session,
		).Store(&payload); err != nil {
			return classifySecretErr(err)
		}
		out = append([]byte{}, payload.Value...)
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
		if err := unlockObjects(conn, locked); err != nil {
			return err
		}
		for _, item := range slices.Concat(unlocked, locked) {
			var prompt dbus.ObjectPath
			if err := secretObj(conn, item).Call(secretItemIface+".Delete", 0).Store(&prompt); err != nil {
				return classifySecretErr(err)
			}
			if err := maybeWaitPrompt(conn, prompt); err != nil {
				return err
			}
		}
		return nil
	})
}
