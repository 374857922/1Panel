package fleet

// Compatibility is explicit and deliberately independent of numerical
// version ordering. Unknown future migrations require a reviewed policy.
const ReleaseBeta2="v0.1.0-fleet-beta.2"
const ReleaseBeta3="v0.1.0-fleet-beta.3"
const ReleaseBeta4="v0.1.0-fleet-beta.4"
const ReleaseBeta4Fix="v0.1.1-fleet-beta.4"
const ReleaseBeta4Migration="v0.1.2-fleet-beta.4"
const ReleaseBeta4OwnerCompat="v0.1.3-fleet-beta.4"
const legacyBeta3Revision="65ae4b4384535def13a9a8bd9274a3f43739cc54"

func CheckReleaseUpgrade(current,target string)error{
 if (current==ReleaseBeta2&&target==ReleaseBeta3)||(current==ReleaseBeta3&&target==ReleaseBeta4)||(current==ReleaseBeta4&&target==ReleaseBeta4Fix)||(current==ReleaseBeta4Fix&&target==ReleaseBeta4Migration)||(current==ReleaseBeta4Migration&&target==ReleaseBeta4OwnerCompat){return nil}
 return ErrReleaseInvalid
}
// During rolling upgrade, adjacent reviewed versions use Fleet protocol v1.
// This is a declared protocol policy, not proof of real migration tests.
func CheckReleasePeer(core,agent string)error{
 if core==ReleaseBeta4OwnerCompat||agent==ReleaseBeta4OwnerCompat{
  if (core==ReleaseBeta4Migration||core==ReleaseBeta4OwnerCompat)&&(agent==ReleaseBeta4Migration||agent==ReleaseBeta4OwnerCompat){return nil};return ErrReleaseInvalid
 }
 if core==ReleaseBeta4Migration||agent==ReleaseBeta4Migration{
  if (core==ReleaseBeta4Fix||core==ReleaseBeta4Migration)&&(agent==ReleaseBeta4Fix||agent==ReleaseBeta4Migration){return nil};return ErrReleaseInvalid
 }
 if (core==ReleaseBeta3||core==ReleaseBeta4||core==ReleaseBeta4Fix)&&(agent==ReleaseBeta3||agent==ReleaseBeta4||agent==ReleaseBeta4Fix){return nil}
 return ErrReleaseInvalid
}
func HealthReleaseVersion(h Health)string{
 if h.ReleaseVersion!=""{return h.ReleaseVersion}
 // The historical beta.3 health protocol exposed only a build revision.
 // Never guess from arbitrary Git SHAs or upstream native version values.
 if h.BuildRevision==legacyBeta3Revision{return ReleaseBeta3}
 return ""
}
