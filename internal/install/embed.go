package install

import _ "embed"

//go:embed assets/install.sh
var embeddedInstallScript string
