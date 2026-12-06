//go:build linux

package fleet

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/crypto/scrypt"
)

const caBackupMagic = "FLEET-CA-BACKUP-V1"
const caBackupSaltSize = 32
const maxCABackupSize = maxCAFileBytes + 1024
var errCABackup = errors.New("invalid Fleet CA backup or passphrase")

func backupAEAD(passphrase, salt []byte) (cipher.AEAD,error) {
	if len(passphrase)<12 || len(passphrase)>1024 || len(salt)!=caBackupSaltSize {return nil,errCABackup}
	key,err:=scrypt.Key(passphrase,salt,1<<16,8,1,32)
	if err!=nil{return nil,err}
	defer clear(key)
	block,err:=aes.NewCipher(key)
	if err!=nil{return nil,err}
	return cipher.NewGCM(block)
}

func backupAAD(controlPlaneID string, header []byte) []byte {
	return append(append([]byte(controlPlaneID),0),header...)
}

// EncryptStoredCABackup reads only an explicitly valid local root. The output
// contains no plaintext private key, uses a fresh salt/nonce and binds the
// ciphertext to the stable control plane UUID.
func EncryptStoredCABackup(dir,controlPlaneID string,passphrase []byte,now time.Time)([]byte,error){
	ca,err:=LoadStoredCA(dir,controlPlaneID,now)
	if err!=nil{return nil,err}
	key,err:=ca.PrivateKeyPEM()
	if err!=nil{return nil,err}
	defer clear(key)
	plain:=append(ca.CertificatePEM(),key...)
	defer clear(plain)
	salt:=make([]byte,caBackupSaltSize)
	if _,err:=io.ReadFull(rand.Reader,salt);err!=nil{return nil,err}
	aead,err:=backupAEAD(passphrase,salt)
	if err!=nil{return nil,err}
	nonce:=make([]byte,aead.NonceSize())
	if _,err:=io.ReadFull(rand.Reader,nonce);err!=nil{return nil,err}
	header:=append(append([]byte(caBackupMagic),salt...),nonce...)
	sealed:=aead.Seal(nil,nonce,plain,backupAAD(controlPlaneID,header))
	return append(header,sealed...),nil
}

func decodeCABackup(data []byte,controlPlaneID,expectedFingerprint string,passphrase []byte,now time.Time)(*CertificateAuthority,error){
	prefix:=len(caBackupMagic)+caBackupSaltSize
	if !isFleetUUID(controlPlaneID)||now.IsZero()||len(data)<prefix+12+16||len(data)>maxCABackupSize||!bytes.HasPrefix(data,[]byte(caBackupMagic)){return nil,errCABackup}
	aead,err:=backupAEAD(passphrase,data[len(caBackupMagic):prefix])
	if err!=nil{return nil,err}
	headerEnd:=prefix+aead.NonceSize()
	plain,err:=aead.Open(nil,data[prefix:headerEnd],data[headerEnd:],backupAAD(controlPlaneID,data[:headerEnd]))
	if err!=nil{return nil,errCABackup}
	defer clear(plain)
	i:=bytes.Index(plain,[]byte("-----BEGIN EC PRIVATE KEY-----"))
	if i<=0{return nil,errCABackup}
	ca,err:=LoadCertificateAuthority(plain[:i],plain[i:])
	if err!=nil||ca.certificate.Subject.CommonName!="1Panel Fleet CA "+controlPlaneID||now.Before(ca.certificate.NotBefore)||!now.Before(ca.certificate.NotAfter){return nil,errCABackup}
	fp,err:=CertificateFingerprint(ca.CertificatePEM())
	if err!=nil||fp!=expectedFingerprint{return nil,errCABackup}
	return ca,nil
}

func VerifyCABackup(data []byte,controlPlaneID,expectedFingerprint string,passphrase []byte,now time.Time)error{
	_,err:=decodeCABackup(data,controlPlaneID,expectedFingerprint,passphrase,now)
	return err
}

// RestoreCABackup refuses replacement even if the existing ca.pem is corrupt.
// Recovery is into a separate, protected directory, then operator-controlled.
func RestoreCABackup(dir string,data []byte,controlPlaneID,expectedFingerprint string,passphrase []byte,now time.Time)error{
	ca,err:=decodeCABackup(data,controlPlaneID,expectedFingerprint,passphrase,now)
	if err!=nil{return err}
	return SaveNewCA(dir,ca)
}

func SaveCABackupFile(path string,data []byte)error{
	dir:=filepath.Dir(path)
	if err:=checkCADirectory(dir);err!=nil{return err}
	if !filepath.IsAbs(path)||filepath.Clean(path)!=path||len(data)>maxCABackupSize||!bytes.HasPrefix(data,[]byte(caBackupMagic)){return errCABackup}
	f,err:=os.CreateTemp(dir,".fleet-ca-backup-")
	if err!=nil{return err}
	defer os.Remove(f.Name())
	defer f.Close()
	if _,err=f.Write(data);err!=nil{return err}
	if err=f.Sync();err!=nil{return err}
	if err=f.Close();err!=nil{return err}
	if err=os.Link(f.Name(),path);err!=nil{return err}
	d,err:=os.Open(dir)
	if err!=nil{return err}
	defer d.Close()
	return d.Sync()
}

func ReadCABackupFile(path string)([]byte,error){
	if !filepath.IsAbs(path)||filepath.Clean(path)!=path{return nil,errCABackup}
	if err:=checkCADirectory(filepath.Dir(path));err!=nil{return nil,err}
	fd,err:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK,0)
	if err!=nil{return nil,err}
	f:=os.NewFile(uintptr(fd),path)
	defer f.Close()
	st,err:=f.Stat()
	if err!=nil||!st.Mode().IsRegular()||st.Mode().Perm()!=0600||!ownedByProcess(st)||st.Size()>maxCABackupSize{return nil,errCABackup}
	data,err:=io.ReadAll(io.LimitReader(f,maxCABackupSize+1))
	if err!=nil||len(data)>maxCABackupSize{return nil,errCABackup}
	return data,nil
}
