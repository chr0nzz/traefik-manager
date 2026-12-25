package gate

import "net/http"

func (c *Call) CheckSession() {
	c.q.checkInactivity()
	c.q.flush()
}

func (c *Call) EndOldSession() {
	if !pyTruthySession(c.q.get("authenticated")) {
		return
	}
	epoch, ok := pyIntValue(c.q.get("epoch"))
	idle, readable := c.q.idleTooLong()
	if !ok || !readable || idle || epoch != c.q.loadSettings().SessionEpoch {
		c.CheckSession()
	}
}

func (c *Call) SignedIn() bool { return pyTruthySession(c.q.get("authenticated")) }

func (c *Call) SetupClosed() Reply {
	return Reply{Status: http.StatusServiceUnavailable, Ctype: "text/plain; charset=utf-8", Body: []byte(c.q.t(msgSetupLocked))}
}
