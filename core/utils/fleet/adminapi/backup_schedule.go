package adminapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/robfig/cron/v3"
)

// Only backup-specific fields are accepted. Do not accept native shell, URL,
// command, alert or arbitrary executor fields through the batch endpoint.
type backupSchedule struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Spec string `json:"spec"`
	SourceDir string `json:"sourceDir,omitempty"`
	AppID string `json:"appID,omitempty"`
	Website string `json:"website,omitempty"`
	DBType string `json:"dbType,omitempty"`
	DBName string `json:"dbName,omitempty"`
	SourceAccountIDs string `json:"sourceAccountIDs"`
	DownloadAccountID uint64 `json:"downloadAccountID"`
	RetainCopies int `json:"retainCopies"`
	RetryTimes int `json:"retryTimes"`
	Timeout int `json:"timeout"`
}
var scheduleName=regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")
var scheduleExpression=regexp.MustCompile("^[0-9A-Za-z*/?, -]+$")
func positiveAccountList(value string,download uint64)bool{
	if len(value)==0||len(value)>512||download==0{return false}
	seen:=map[uint64]bool{}
	for _,s:=range strings.Split(value,","){
		id,e:=strconv.ParseUint(s,10,64)
		if e!=nil||id==0||strconv.FormatUint(id,10)!=s||seen[id]{return false}
		seen[id]=true
	}
	return len(seen)<=16&&seen[download]
}
func prepareBackupSchedule(raw json.RawMessage,confirm bool)(json.RawMessage,error){
	bad:=errors.New("invalid backup schedule")
	var p backupSchedule
	dec:=json.NewDecoder(bytes.NewReader(raw));dec.DisallowUnknownFields()
	if !confirm||dec.Decode(&p)!=nil{return nil,bad}
	var extra any;if dec.Decode(&extra)!=io.EOF{return nil,bad}
	if !scheduleName.MatchString(p.Name)||len(p.Spec)>128||len(strings.Fields(p.Spec))!=5||!scheduleExpression.MatchString(p.Spec){return nil,bad}
	parser:=cron.NewParser(cron.Minute|cron.Hour|cron.Dom|cron.Month|cron.Dow)
	if _,e:=parser.Parse(p.Spec);e!=nil{return nil,bad}
	if !positiveAccountList(p.SourceAccountIDs,p.DownloadAccountID)||p.RetainCopies<1||p.RetainCopies>1000||p.RetryTimes<0||p.RetryTimes>5||p.Timeout<60||p.Timeout>86400{return nil,bad}
	for _,v:=range []string{p.AppID,p.Website,p.DBName}{
		if len(v)>4096||strings.ContainsAny(v,"\x00\r\n"){return nil,bad}
	}
	// Require a single explicit resource selector for the chosen type.
	switch p.Type{
	case "directory":
		if !validTransferPath(p.SourceDir)||strings.Contains(p.SourceDir,",")||p.AppID!=""||p.Website!=""||p.DBType!=""||p.DBName!=""{return nil,bad}
	case "app":
		if p.AppID!="all"{
			for _,s:=range strings.Split(p.AppID,","){v,e:=strconv.ParseUint(s,10,64);if e!=nil||v==0||strconv.FormatUint(v,10)!=s{return nil,bad}}
		}
		if p.SourceDir!=""||p.Website!=""||p.DBType!=""||p.DBName!=""{return nil,bad}
	case "website":
		if strings.TrimSpace(p.Website)==""||p.SourceDir!=""||p.AppID!=""||p.DBType!=""||p.DBName!=""{return nil,bad}
	case "database":
		switch p.DBType{case "mysql","mysql-cluster","mariadb","postgresql","postgresql-cluster","mongodb":default:return nil,bad}
		if strings.TrimSpace(p.DBName)==""||p.SourceDir!=""||p.AppID!=""||p.Website!=""{return nil,bad}
	default:return nil,bad
	}
	encoded,err:=json.Marshal(p);if err!=nil{return nil,err}
	var body map[string]json.RawMessage
	if err=json.Unmarshal(encoded,&body);err!=nil{return nil,err}
	body["specCustom"]=json.RawMessage("true")
	body["isDir"]=json.RawMessage("true")
	return json.Marshal(body)
}
