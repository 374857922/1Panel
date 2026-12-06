package fleet

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
)

const AgentLeafRenewalPath="/fleet/v1/certificate/renew"

type AgentLeafRenewal struct {
	PreviousFingerprint string `json:"previousFingerprint"`
	Certificate string `json:"certificate"`
}
func(r AgentLeafRenewal)Valid()bool{
	b,err:=hex.DecodeString(r.PreviousFingerprint)
	return err==nil&&len(b)==32&&len(r.Certificate)>0&&len(r.Certificate)<=16<<10
}
var ErrAgentRenewalUnavailable=errors.New("Fleet Agent renewal unavailable")

func CheckAgentLeafRenewal(ctx context.Context,client *http.Client,ep AgentEndpoint)error{
	return requestAgentLeafRenewal(ctx,client,ep,http.MethodGet,nil)
}
func RemoteRenewAgentLeaf(ctx context.Context,client *http.Client,ep AgentEndpoint,r AgentLeafRenewal)error{
	if !r.Valid(){return ErrInvalidCertificate}
	data,err:=json.Marshal(r)
	if err!=nil{return err}
	return requestAgentLeafRenewal(ctx,client,ep,http.MethodPost,data)
}
func requestAgentLeafRenewal(ctx context.Context,client *http.Client,ep AgentEndpoint,method string,data []byte)error{
	if client==nil||ep.URL()==""{return ErrInvalidAgentEndpoint}
	req,err:=http.NewRequestWithContext(ctx,method,ep.URL()+AgentLeafRenewalPath,bytes.NewReader(data))
	if err!=nil{return err}
	if method==http.MethodPost{req.Header.Set("Content-Type","application/json")}
	resp,err:=client.Do(req)
	if err!=nil{return err}
	defer resp.Body.Close()
	if resp.StatusCode!=http.StatusNoContent{return ErrAgentRenewalUnavailable}
	return nil
}
