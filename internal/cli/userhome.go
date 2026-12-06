package cli

import "os/user"

// userLookupHome is pwd.getpwuid(os.getuid()).pw_dir (hermes_constants.get_real_home).
func userLookupHome() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return u.HomeDir, nil
}
