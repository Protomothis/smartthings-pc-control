// Package secureacl locks the install folder down (#126).
//
// The service runs as SYSTEM straight from the folder the exe was put in,
// and reads config.json and state.json from the same place. A folder made
// directly under C:\ (C:\PC Control) inherits "Authenticated Users: Modify"
// from the drive root, so any logged-in standard user could replace the exe
// or edit the config and get code running as SYSTEM. Apply gives the folder
// a protected DACL of its own — SYSTEM and Administrators full control,
// Users read & execute — so nothing from C:\ leaks in, and resets every
// file and folder below it to inherit only that. Files made private on
// purpose (config.json, state.json: private.go, #131) are tighter than the
// folder and left as they are.
//
// LockInstallDir is what the elevated installer and the service call: it
// first refuses folders that are not the app's own (a drive root, Windows,
// a user profile, a shared Program Files root, a large tree), because
// tightening those would lock users out of their own files.
//
// On Linux (#185) the same calls use plain file modes instead of DACLs:
// private files are 0600 and the locked folder 0700 (secureacl_linux.go).
package secureacl

import "errors"

// MaxEntries bounds the folder LockInstallDir accepts. The app's own folder
// holds a handful of files (exe, config.json, state.json, service.log.*);
// a tree this large is somebody's tools or source folder, not ours.
const MaxEntries = 500

// ErrNotDedicated wraps every reason LockInstallDir refuses a folder.
var ErrNotDedicated = errors.New("not a dedicated install folder")

// ErrNotPrivate wraps a WritePrivateFile error that came after the data was
// written: the file is saved but its DACL could not be made private (a FAT
// drive, a reparse point). Callers log it and carry on, like the plaintext
// fallback for the bot token.
var ErrNotPrivate = errors.New("file not restricted to SYSTEM and Administrators")
