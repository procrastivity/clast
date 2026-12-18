package registry

import "github.com/procrastivity/remotekey"

// CurrentKey returns stored — a Project's recorded remote key — in the
// current remotekey format (<host>/<path>, no port). A legacy key written
// before clast adopted remotekey can still carry a port
// ("gitlab.example.com:2222/g/p"); remotekey.Rekey drops it. A stored key
// that is already current comes back unchanged.
//
// Every compare of a stored Project.Remote against an observed key (one
// that remotekey.Normalize produced from a clone's remote URL) goes through
// CurrentKey, so a legacy key still matches its clones. CurrentKey never
// writes: `clast adopt` is the one explicit rewrite of a stored key.
//
// "" (a keyless project) and a stored key that Rekey refuses both come back
// unchanged. A refused key cannot equal any Normalize output, so it matches
// no clone; doctor reports it (advisory.invalid-remote-key).
func CurrentKey(stored string) string {
	if stored == "" {
		return ""
	}
	current, _, err := remotekey.Rekey(stored)
	if err != nil {
		return stored
	}
	return current
}
