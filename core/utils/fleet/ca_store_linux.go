//go:build linux

package fleet

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const maxCAFileBytes = 64 << 10

// SaveNewCA persists the certificate and key together in an exclusive 0600
// file. The caller supplies a trusted, existing directory owned by the process
// user, inaccessible to other users. Never overwrite an existing CA.
func SaveNewCA(dir string, ca *CertificateAuthority) error {
	if err:=checkCADirectory(dir);err!=nil{return err}
	if ca==nil{return ErrInvalidCA}
	key,err:=ca.PrivateKeyPEM()
	if err!=nil{return err}
	data:=append(ca.CertificatePEM(),key...)
	tmp,err:=os.CreateTemp(dir,".fleet-ca-")
	if err!=nil{return err}
	defer os.Remove(tmp.Name())
	if _,err=tmp.Write(data);err!=nil{tmp.Close();return err}
	if err=tmp.Sync();err!=nil{tmp.Close();return err}
	if err=tmp.Close();err!=nil{return err}
	// Hard link publishes a complete file atomically without replacement.
	if err=os.Link(tmp.Name(),filepath.Join(dir,"ca.pem"));err!=nil{return err}
	d,err:=os.Open(dir)
	if err!=nil{return err}
	defer d.Close()
	return d.Sync()
}

// LoadStoredCA refuses symlinks, excessive permissions, non-regular files,
// malformed bundles, mismatched control plane IDs and expired roots.
// A missing or corrupt file is an error, never an implicit CA rotation.
func LoadStoredCA(dir,controlPlaneID string,now time.Time)(*CertificateAuthority,error){
	if !isFleetUUID(controlPlaneID)||now.IsZero(){return nil,ErrInvalidCA}
	if err:=checkCADirectory(dir);err!=nil{return nil,err}
	fd,err:=syscall.Open(filepath.Join(dir,"ca.pem"),syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK,0)
	if err!=nil{return nil,err}
	f:=os.NewFile(uintptr(fd),"ca.pem")
	defer f.Close()
	st,err:=f.Stat()
	if err!=nil{return nil,err}
	if !st.Mode().IsRegular() || st.Mode().Perm()!=0600 || !ownedByProcess(st) || st.Size()>maxCAFileBytes {return nil,ErrInvalidCA}
	data,err:=io.ReadAll(io.LimitReader(f,maxCAFileBytes+1))
	if err!=nil{return nil,err}
	if len(data)>maxCAFileBytes{return nil,ErrInvalidCA}
	marker:=[]byte("-----BEGIN EC PRIVATE KEY-----")
	i:=bytes.Index(data,marker)
	if i<=0{return nil,ErrInvalidCA}
	ca,err:=LoadCertificateAuthority(data[:i],data[i:])
	if err!=nil{return nil,err}
	if ca.certificate.Subject.CommonName!="1Panel Fleet CA "+controlPlaneID || now.Before(ca.certificate.NotBefore)||!now.Before(ca.certificate.NotAfter){return nil,ErrInvalidCA}
	return ca,nil
}

func ownedByProcess(st os.FileInfo)bool{
	s,ok:=st.Sys().(*syscall.Stat_t)
	return ok && s.Uid==uint32(os.Geteuid())
}

func checkCADirectory(dir string)error{
	if !filepath.IsAbs(dir)||filepath.Clean(dir)!=dir{return ErrInvalidCA}
	st,err:=os.Lstat(dir)
	if err!=nil{return err}
	if !st.IsDir() || st.Mode().Perm()!=0700 || !ownedByProcess(st){return errors.New("Fleet CA directory must be owned by service user with mode 0700")}
	// The caller must provision trusted parent directories; this check is not
	// a substitute for OS-level protection against privileged local attackers.
	resolved,err:=filepath.EvalSymlinks(dir)
	if err!=nil || resolved!=dir{return ErrInvalidCA}
	return nil
}
