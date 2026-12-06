package adminapi

import (
	"crypto/x509"
	"encoding/pem"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/gin-gonic/gin"
)

func (a API) certificateInventory(c *gin.Context) {
	n, yes := limit(c)
	if !yes { return }
	page, err := a.Store.CertificateInventory(c.Request.Context(), c.Query("status"), c.Query("after"), n)
	if err!=nil { result(c,nil,err);return }
	root:=gin.H{"status":"unavailable"}
	if a.LoadCA!=nil {
		_,ca,e:=a.LoadCA()
		if e==nil && ca!=nil {
			public:=ca.CertificatePEM()
			block,_:=pem.Decode(public)
			if block!=nil {
				cert,e:=x509.ParseCertificate(block.Bytes)
				fp,fe:=fleet.CertificateFingerprint(public)
				if e==nil && fe==nil {
					now:=time.Now()
					status:="valid"
					switch {
					case !now.Before(cert.NotAfter):status="expired"
					case now.Before(cert.NotBefore):status="not_yet_valid"
					case !cert.NotAfter.After(now.Add(180*24*time.Hour)):status="expiring"
					}
					root=gin.H{"status":status,"notAfter":cert.NotAfter,"fingerprint":fp}
				}
			}
		}
	}
	ok(c,gin.H{"items":page.Items,"nextAfter":page.NextAfter,"ca":root})
}
