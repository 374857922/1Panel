package adminapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestAdminRegistration(t *testing.T){
	gin.SetMode(gin.TestMode)
	db,err:=gorm.Open(sqlite.Open(filepath.Join(t.TempDir(),"test.db")),&gorm.Config{Logger:logger.Default.LogMode(logger.Silent)})
	if err!=nil{t.Fatal(err)}
	raw,err:=db.DB();if err!=nil{t.Fatal(err)};raw.SetMaxOpenConns(1);defer raw.Close()
	for _,migrate:=range []func(*gorm.DB)error{registry.Migrate,registry.MigrateCredentials,registry.MigrateManagement}{if err:=migrate(db);err!=nil{t.Fatal(err)}}
	r:=gin.New()
	cp:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
	ca,err:=fleet.NewCertificateAuthority(cp,time.Now().UTC().Truncate(time.Second),5*365*24*time.Hour)
	if err!=nil{t.Fatal(err)}
	caReady:=false
	var exportedClient []byte
	API{PrepareClient:func(cp,node string,ca *fleet.CertificateAuthority)([]byte,error){
		if exportedClient!=nil{return exportedClient,nil}
		cert,_,err:=ca.IssueControlPlaneClientCertificate(cp,node,time.Now().UTC().Truncate(time.Second),24*time.Hour)
		if err==nil{exportedClient=cert}
		return cert,err
	},LoadCA:func()(string,*fleet.CertificateAuthority,error){
		if !caReady{return "",nil,errors.New("not configured")}
		return cp,ca,nil
	},Store:registry.NewManagement(db),Authorize:func(c *gin.Context)(string,error){if c.GetHeader("Test-Admin")!="yes"{return "",errors.New("denied")};return "admin",nil}}.Register(r.Group("/fleet"))
	call:=func(method,path,body string,admin,secure bool,status int)[]byte{
		t.Helper()
		scheme:="http://";if secure{scheme="https://"}
		req:=httptest.NewRequest(method,scheme+"panel.invalid/fleet"+path,strings.NewReader(body))
		req.Header.Set("Content-Type","application/json")
		if admin{req.Header.Set("Test-Admin","yes")}
		w:=httptest.NewRecorder();r.ServeHTTP(w,req)
		if w.Code!=status{t.Fatalf("%s %s: %d want %d: %s",method,path,w.Code,status,w.Body.String())}
		if w.Header().Get("Cache-Control")!="no-store"{t.Fatal("cache header missing")}
		return w.Body.Bytes()
	}
	issue:=`{"name":"edge","endpoint":"https://10.0.0.2:9443","expiresInSeconds":600}`
	call("POST","/enrollments",issue,false,true,403)
	call("POST","/enrollments",issue,true,false,403)
	call("POST","/enrollments",`{"unknown":true}`,true,true,400)
	call("POST","/enrollments",issue+" {}",true,true,400)
	call("POST","/enrollments",`{"name":"`+strings.Repeat("x",100<<10)+`"}`,true,true,400)
	var i struct{Data registry.IssuedInvitation `json:"data"`}
	if err:=json.Unmarshal(call("POST","/enrollments",issue,true,true,200),&i);err!=nil||i.Data.Token==""{t.Fatal("missing token")}
	_,csr,err:=fleet.GenerateAgentKeyAndCSR();if err!=nil{t.Fatal(err)}
	body,_:=json.Marshal(map[string]string{"token":i.Data.Token,"csr":string(csr)})
	var node struct{Data registry.Node `json:"data"`}
	if err:=json.Unmarshal(call("POST","/enrollments/consume",string(body),true,true,200),&node);err!=nil||node.Data.ID==""{t.Fatal("missing node")}
	id:=node.Data.ID
	call("POST","/enrollments/consume",string(body),true,true,409)
	call("POST","/nodes/"+id+"/approve",`{"fingerprint":"`+strings.Repeat("0",64)+`"}`,true,true,409)
	call("POST","/nodes/"+id+"/approve",`{"fingerprint":"`+node.Data.CSRFingerprint+`"}`,true,true,200)
	call("PATCH","/nodes/"+id,"null",true,true,400)
	call("PATCH","/nodes/"+id,`{"group":"US"}`,true,true,400)
	call("PATCH","/nodes/"+id,`{"displayName":"US A","group":"US","remark":""}`,true,true,200)
	list:=call("GET","/nodes?group=US&state=approved","",true,true,200)
	if !bytes.Contains(list,[]byte("US A"))||bytes.Contains(list,csr){t.Fatal("list metadata or redaction")}
	batchBody:=`{"ids":["`+id+`"],"action":"group","group":"Batch"}`
	call("POST","/batch",batchBody,false,true,403)
	call("POST","/batch",batchBody,true,false,403)
	call("POST","/batch",`{"ids":["`+id+`","`+id+`"],"action":"disable"}`,true,true,400)
	call("POST","/batch",`{"ids":["`+id+`"],"action":"group"}`,true,true,400)
	call("POST","/batch",`{"ids":["`+id+`"],"action":"unknown"}`,true,true,400)
	var batch struct{Data []registry.BatchResult `json:"data"`}
	if err:=json.Unmarshal(call("POST","/batch",batchBody,true,true,200),&batch);err!=nil||len(batch.Data)!=1||batch.Data[0].State!="confirmed"{t.Fatalf("batch result: %+v %v",batch,err)}
	if data:=call("GET","/nodes/"+id,"",true,true,200);!bytes.Contains(data,[]byte(`"group":"Batch"`))||!bytes.Contains(data,[]byte("US A")){t.Fatal("group mutation lost metadata")}
	call("POST","/nodes/"+id+"/certificate","",true,true,503)
	caReady=true
	signed:=call("POST","/nodes/"+id+"/certificate","",true,true,200)
	if !bytes.Contains(signed,[]byte("BEGIN CERTIFICATE"))||bytes.Contains(signed,[]byte("PRIVATE KEY")){t.Fatal("invalid certificate response")}
	call("POST","/nodes/"+id+"/certificate","",true,true,409)
	call("GET","/nodes/"+id+"/certificate","",true,true,200)
	paired:=call("POST","/nodes/"+id+"/pairing","",true,true,200)
	var bundle struct{Data fleet.Pairing `json:"data"`}
	if err:=json.Unmarshal(paired,&bundle);err!=nil||bundle.Data.NodeID!=id||bundle.Data.Endpoint!="https://10.0.0.2:9443"||bundle.Data.CoreCertificate==""||bytes.Contains(paired,[]byte("PRIVATE KEY")){t.Fatal("invalid public pairing export")}
	fp,err:=fleet.CertificateFingerprint(ca.CertificatePEM())
	if err!=nil{t.Fatal(err)}
	if _,err=bundle.Data.Validate(fp,time.Now());err!=nil{t.Fatal(err)}
	call("POST","/nodes/"+id+"/probe","",true,true,503)
	call("POST","/nodes/"+id+"/disable","",true,true,200)
	call("POST","/nodes/"+id+"/pairing","",true,true,409)
	call("GET","/nodes/"+id+"/certificate","",true,true,404)
	call("POST","/nodes/"+id+"/enable","",true,true,200)
	call("DELETE","/nodes/"+id,"",true,true,409)
	call("POST","/nodes/"+id+"/revoke","",true,true,200)
	call("DELETE","/nodes/"+id,"",true,true,200)
	call("GET","/nodes/"+id,"",true,true,404)
	audit:=call("GET","/audit","",true,true,200)
	if bytes.Contains(audit,[]byte(i.Data.Token)){t.Fatal("token leaked")}
}
