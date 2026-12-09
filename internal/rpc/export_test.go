package rpc

import "time"

const InfoTTL = infoTTL

func (h *RemoteHost) SetInfoNow(now func() time.Time) {
	h.now = now
}
