package fleet

// Compatibility is explicit and deliberately independent of numerical
// version ordering. Unknown future migrations require a reviewed policy.
const ReleaseBeta2="v0.1.0-fleet-beta.2"
const ReleaseBeta3="v0.1.0-fleet-beta.3"
const ReleaseBeta4="v0.1.0-fleet-beta.4"
const ReleaseBeta4Fix="v0.1.1-fleet-beta.4"
const ReleaseBeta4Migration="v0.1.2-fleet-beta.4"
const ReleaseBeta4OwnerCompat="v0.1.3-fleet-beta.4"
const ReleaseRollingBridge = "v0.1.4-fleet-beta.4"
const legacyBeta3Revision="65ae4b4384535def13a9a8bd9274a3f43739cc54"

func CheckReleaseUpgrade(current,target string)error{
 if (current==ReleaseBeta2&&target==ReleaseBeta3)||(current==ReleaseBeta3&&target==ReleaseBeta4)||(current==ReleaseBeta4&&target==ReleaseBeta4Fix)||(current==ReleaseBeta4Fix&&target==ReleaseBeta4Migration)||(current==ReleaseBeta4Migration&&target==ReleaseBeta4OwnerCompat)||(current==ReleaseBeta4OwnerCompat&&target==ReleaseRollingBridge){return nil}
 return ErrReleaseInvalid
}

// allowsSignedSources validates explicit compatibility for the rolling-upgrade
// protocol introduced by the bridge. Older manifests retain their fixed rules.
func (m ReleaseManifest) allowsSignedSources() bool {
	if len(m.UpgradeFrom) > 4 {
		return false
	}
	for i, source := range m.UpgradeFrom {
		minimum, err := CompareReleaseTags(source, ReleaseRollingBridge)
		order, orderErr := CompareReleaseTags(source, m.Version)
		if err != nil || orderErr != nil || minimum < 0 || order >= 0 {
			return false
		}
		for _, previous := range m.UpgradeFrom[:i] {
			if source == previous {
				return false
			}
		}
	}
	return true
}

// CheckUpgradeFrom applies the policy of a manifest authenticated by release
// verification. An unsigned version string cannot enable a new migration.
func (m ReleaseManifest) CheckUpgradeFrom(current string) error {
	if len(m.UpgradeFrom) == 0 {
		return CheckReleaseUpgrade(current, m.Version)
	}
	if m.allowsSignedSources() {
		for _, source := range m.UpgradeFrom {
			if current == source {
				return nil
			}
		}
	}
	return ErrReleaseInvalid
}

func (m ReleaseManifest) CheckRolloutCore(core string) error {
	// Published v0.1.3 agents cannot admit this transition over HTTP. The
	// independent local bridge must initialize it before remote rollouts.
	if m.Version == ReleaseRollingBridge {
		return ErrReleaseInvalid
	}
	if len(m.UpgradeFrom) == 0 {
		return CheckReleasePeer(core, m.Version)
	}
	if core == m.Version && m.allowsSignedSources() {
		return nil
	}
	return m.CheckUpgradeFrom(core)
}

func (m ReleaseManifest) CheckRollout(core, agent string) error {
	if m.CheckRolloutCore(core) != nil || m.CheckUpgradeFrom(agent) != nil {
		return ErrReleaseInvalid
	}
	if len(m.UpgradeFrom) == 0 {
		return CheckReleasePeer(core, agent)
	}
	return nil
}

// During rolling upgrade, adjacent reviewed versions use Fleet protocol v1.
// This is a declared protocol policy, not proof of real migration tests.
func CheckReleasePeer(core,agent string)error{
	if core == ReleaseRollingBridge || agent == ReleaseRollingBridge {
		if (core == ReleaseRollingBridge || core == ReleaseBeta4OwnerCompat) && (agent == ReleaseRollingBridge || agent == ReleaseBeta4OwnerCompat) {
			return nil
		}
		return ErrReleaseInvalid
	}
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
