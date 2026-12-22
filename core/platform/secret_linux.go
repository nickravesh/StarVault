//go:build linux

package platform

import (
	"errors"
	"fmt"
	"time"

	"github.com/godbus/dbus/v5"
)

// systemSecret is an item in the Secret Service's default collection:
// GNOME Keyring, KWallet or another program that provides it.
type systemSecret struct{ n SecretName }

const (
	secretDest  = "org.freedesktop.secrets"
	secretPath  = "/org/freedesktop/secrets"
	secretIface = "org.freedesktop.Secret."
	noPrompt    = dbus.ObjectPath("/")
	// secretWait is how long a person has to unlock the keyring.
	secretWait = 2 * time.Minute
)

// dbusSecret is the Secret Service's Secret struct.
type dbusSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

func (s systemSecret) attributes() map[string]string {
	return map[string]string{"service": s.n.Service, "account": s.n.Account}
}

// keyring is an open session with the Secret Service.
type keyring struct {
	conn    *dbus.Conn
	svc     dbus.BusObject
	session dbus.ObjectPath
}

func openKeyring() (*keyring, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoSecretStore, err)
	}
	k := &keyring{conn: conn, svc: conn.Object(secretDest, secretPath)}
	// The secret crosses the user's own session bus, which only the user's
	// processes can join.
	var out dbus.Variant
	if err := k.svc.Call(secretIface+"Service.OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&out, &k.session); err != nil {
		conn.Close()
		return nil, fmt.Errorf("%w: %v", ErrNoSecretStore, err)
	}
	return k, nil
}

func (k *keyring) close() {
	k.conn.Object(secretDest, k.session).Call(secretIface+"Session.Close", dbus.FlagNoReplyExpected)
	k.conn.Close()
}

// prompt shows the keyring's own question, if it has one, and waits for the
// answer.
func (k *keyring) prompt(path dbus.ObjectPath) (dbus.Variant, error) {
	var none dbus.Variant
	if path == noPrompt || path == "" {
		return none, nil
	}
	ch := make(chan *dbus.Signal, 4)
	k.conn.Signal(ch)
	defer k.conn.RemoveSignal(ch)
	if err := k.conn.AddMatchSignal(dbus.WithMatchObjectPath(path), dbus.WithMatchInterface(secretIface+"Prompt")); err != nil {
		return none, err
	}
	if err := k.conn.Object(secretDest, path).Call(secretIface+"Prompt.Prompt", 0, "").Err; err != nil {
		return none, err
	}
	timeout := time.After(secretWait)
	for {
		select {
		case sig := <-ch:
			if sig == nil {
				return none, errors.New("the keyring went away")
			}
			if sig.Path != path || sig.Name != secretIface+"Prompt.Completed" || len(sig.Body) < 2 {
				continue
			}
			if dismissed, _ := sig.Body[0].(bool); dismissed {
				return none, errors.New("the keyring wasn't unlocked")
			}
			v, _ := sig.Body[1].(dbus.Variant)
			return v, nil
		case <-timeout:
			return none, errors.New("the keyring wasn't unlocked in time")
		}
	}
}

func (k *keyring) unlock(paths ...dbus.ObjectPath) error {
	var done []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := k.svc.Call(secretIface+"Service.Unlock", 0, paths).Store(&done, &prompt); err != nil {
		return err
	}
	_, err := k.prompt(prompt)
	return err
}

// find returns the items with the secret's attributes.
func (k *keyring) find(attrs map[string]string) (unlocked, locked []dbus.ObjectPath, err error) {
	err = k.svc.Call(secretIface+"Service.SearchItems", 0, attrs).Store(&unlocked, &locked)
	return unlocked, locked, err
}

func (s systemSecret) Get() (string, error) {
	k, err := openKeyring()
	if err != nil {
		return "", err
	}
	defer k.close()
	items, locked, err := k.find(s.attributes())
	if err != nil {
		return "", err
	}
	if len(items) == 0 && len(locked) > 0 {
		if err := k.unlock(locked...); err != nil {
			return "", err
		}
		items = locked
	}
	if len(items) == 0 {
		return "", ErrNoSecret
	}
	var sec dbusSecret
	if err := k.conn.Object(secretDest, items[0]).Call(secretIface+"Item.GetSecret", 0, k.session).Store(&sec); err != nil {
		return "", err
	}
	return string(sec.Value), nil
}

// collection returns the default collection, creating it on a system that
// has none yet.
func (k *keyring) collection() (dbus.ObjectPath, error) {
	var path dbus.ObjectPath
	if err := k.svc.Call(secretIface+"Service.ReadAlias", 0, "default").Store(&path); err != nil {
		return "", err
	}
	if path != noPrompt {
		return path, k.unlock(path)
	}
	var prompt dbus.ObjectPath
	props := map[string]dbus.Variant{secretIface + "Collection.Label": dbus.MakeVariant("Login")}
	if err := k.svc.Call(secretIface+"Service.CreateCollection", 0, props, "default").Store(&path, &prompt); err != nil {
		return "", err
	}
	if path != noPrompt {
		return path, nil
	}
	v, err := k.prompt(prompt)
	if err != nil {
		return "", err
	}
	created, ok := v.Value().(dbus.ObjectPath)
	if !ok || created == noPrompt {
		return "", errors.New("the keyring made no collection")
	}
	return created, nil
}

func (s systemSecret) Set(secret string) error {
	k, err := openKeyring()
	if err != nil {
		return err
	}
	defer k.close()
	col, err := k.collection()
	if err != nil {
		return err
	}
	props := map[string]dbus.Variant{
		secretIface + "Item.Label":      dbus.MakeVariant(s.n.Label),
		secretIface + "Item.Attributes": dbus.MakeVariant(s.attributes()),
	}
	sec := dbusSecret{Session: k.session, Parameters: []byte{}, Value: []byte(secret), ContentType: "text/plain; charset=utf8"}
	var item, prompt dbus.ObjectPath
	const replace = true
	if err := k.conn.Object(secretDest, col).Call(secretIface+"Collection.CreateItem", 0, props, sec, replace).Store(&item, &prompt); err != nil {
		return err
	}
	_, err = k.prompt(prompt)
	return err
}

func (s systemSecret) Delete() error {
	k, err := openKeyring()
	if err != nil {
		return err
	}
	defer k.close()
	items, locked, err := k.find(s.attributes())
	if err != nil {
		return err
	}
	for _, it := range append(items, locked...) {
		var prompt dbus.ObjectPath
		if err := k.conn.Object(secretDest, it).Call(secretIface+"Item.Delete", 0).Store(&prompt); err != nil {
			return err
		}
		if _, err := k.prompt(prompt); err != nil {
			return err
		}
	}
	return nil
}
