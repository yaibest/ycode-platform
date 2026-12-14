// Package deploy holds what installs the platform and its relay servers (README "Install"): install.sh, which the
// platform also serves at /install.sh so that a relay server installs from the platform it joins.
package deploy

import _ "embed"

//go:embed install.sh
var InstallScript string
