//go:build !darwin && !windows && !linux

package platform

// systemSecret has nowhere to keep a secret on this system.
type systemSecret struct{ n SecretName }

func (systemSecret) Get() (string, error) { return "", ErrNoSecretStore }
func (systemSecret) Set(string) error     { return ErrNoSecretStore }
func (systemSecret) Delete() error        { return ErrNoSecretStore }
