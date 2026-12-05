package adminapi

import (
	"encoding/hex"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

func (a API) rotateCert(c *gin.Context) {
	var input struct {
		PreviousFingerprint string `json:"previousFingerprint"`
		Confirm             bool   `json:"confirm"`
	}
	if !read(c, &input) {
		return
	}
	if !input.Confirm || len(input.PreviousFingerprint) != 64 {
		fail(c, http.StatusBadRequest, "FLEET_INVALID_INPUT")
		return
	}
	if _, err := hex.DecodeString(input.PreviousFingerprint); err != nil {
		fail(c, http.StatusBadRequest, "FLEET_INVALID_INPUT")
		return
	}
	if a.LoadCA == nil || a.PrepareClient == nil {
		fail(c, http.StatusServiceUnavailable, "FLEET_CA_UNAVAILABLE")
		return
	}
	cp, ca, err := a.LoadCA()
	if err != nil || ca == nil {
		fail(c, http.StatusServiceUnavailable, "FLEET_CA_UNAVAILABLE")
		return
	}
	ctx := c.Request.Context()
	nodeID := c.Param("id")
	current, err := a.Store.GetCertificate(ctx, nodeID)
	if err != nil {
		result(c, nil, err)
		return
	}
	if current.Fingerprint != input.PreviousFingerprint {
		fail(c, http.StatusConflict, "FLEET_STATE_CONFLICT")
		return
	}
	if _, err := a.PrepareClient(cp, nodeID, ca); err != nil {
		fail(c, http.StatusServiceUnavailable, "FLEET_CLIENT_UNAVAILABLE")
		return
	}
	_, err = a.Store.RotateCertificate(ctx, actor(c), nodeID, cp, ca, 90*24*time.Hour, input.PreviousFingerprint)
	if err != nil {
		result(c, nil, err)
		return
	}
	a.pairing(c)
}
