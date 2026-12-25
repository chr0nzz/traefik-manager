package pages

import "github.com/chr0nzz/traefik-manager/internal/gate"

type SignIn struct {
	signedOut
	Flashes          []gate.Flash
	Next             string
	LocalAuthEnabled bool
	TempPasswordHint bool
	OIDCEnabled      bool
	OIDCDisplayName  string
}

type Code struct{ signedOut }

func (Code) OTPMode() bool { return true }

type ForceChange struct{ signedOut }

func (ForceChange) ForceChangeMode() bool { return true }

type Setup struct {
	signedOut
	Domains            []string
	CertResolver       string
	TraefikAPIURL      string
	TempPasswordMode   bool
	DetectedDomain     string
	DetectedService    string
	DetectedEntryPoint string
	DetectedTabs       []string
}

func (Setup) SetupMode() bool { return true }

type Reset struct {
	signedOut
	OTPRequired bool
}

func (Reset) SetupMode() bool { return true }
func (Reset) ResetMode() bool { return true }

func NewSignIn(c Common, message string) SignIn { return SignIn{signedOut: signedOut{c, message}} }
func NewCode(c Common, message string) Code     { return Code{signedOut{c, message}} }
func NewForceChange(c Common, message string) ForceChange {
	return ForceChange{signedOut{c, message}}
}
func NewSetup(c Common, message string) Setup { return Setup{signedOut: signedOut{c, message}} }
func NewReset(c Common, message string) Reset { return Reset{signedOut: signedOut{c, message}} }
