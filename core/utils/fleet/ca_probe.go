package fleet

import(
 "net"
 "time"
)

const CARolloutProbePort="19443"

// The temporary health listener uses only the enrolled private address, never
// an operator-supplied destination. It cannot shadow the production listener.
func CARolloutProbeEndpoint(endpoint AgentEndpoint)(AgentEndpoint,error){
 if endpoint.URL()==""||portString(endpoint)==CARolloutProbePort{return AgentEndpoint{},ErrInvalidAgentEndpoint}
 return ParseAgentEndpoint("https://"+net.JoinHostPort(endpoint.Address().String(),CARolloutProbePort))
}

type CARolloutBundle struct{
 Transition CATransition `json:"transition"`
 Pairing Pairing `json:"pairing"`
}

func(b CARolloutBundle) ValidateForProbe(current Pairing,expectedNew string,now time.Time)(AgentEndpoint,error){
 v,p:=b.Transition,b.Pairing
 if p.ControlPlaneID!=current.ControlPlaneID||p.NodeID!=current.NodeID||p.Endpoint!=current.Endpoint||p.CAFingerprint!=expectedNew{return AgentEndpoint{},ErrInvalidCertificate}
 if _,err:=VerifyCATransition(v,current.ControlPlaneID,current.CAFingerprint,expectedNew,now);err!=nil{return AgentEndpoint{},err}
 if p.CA!=v.NewRoot{return AgentEndpoint{},ErrInvalidCA}
 ep,err:=p.Validate(expectedNew,now);if err!=nil{return AgentEndpoint{},err}
 return CARolloutProbeEndpoint(ep)
}
