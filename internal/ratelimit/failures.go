package ratelimit

import (
	"os"
	"sync"
)

const (
	DefaultLoginFailures = "30 per minute;200 per hour"
	DefaultOTPFailures   = "10 per minute;30 per hour"
)

type Failures struct {
	Lookup func(string) (string, bool)

	once       sync.Once
	login, otp string
}

func (f *Failures) load() {
	f.once.Do(func() {
		lookup := f.Lookup
		if lookup == nil {
			lookup = os.LookupEnv
		}
		raw, set := lookup("LOGIN_FAILURE_LIMIT")
		f.login = FailureLimit(raw, set, DefaultLoginFailures, nil)
		raw, set = lookup("OTP_FAILURE_LIMIT")
		f.otp = FailureLimit(raw, set, DefaultOTPFailures, nil)
	})
}

func shared(scope, value, def string, exempt func() bool) Limit {
	off := value == ""
	if off {
		value = def
	}
	return Limit{Value: value, Scope: scope, Shared: true, Key: func() string { return "account" },
		Exempt: func() bool { return off || (exempt != nil && exempt()) }}
}

func (f *Failures) Login(exempt func() bool) Limit {
	f.load()
	return shared("login-failures", f.login, DefaultLoginFailures, exempt)
}

func (f *Failures) OTP(exempt func() bool) Limit {
	f.load()
	return shared("otp-failures", f.otp, DefaultOTPFailures, exempt)
}
