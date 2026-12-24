package hatsconfig

// proxycheck.go — the read-only look at proxy.pac that `blackbird hats prove` needs. It opens
// nothing for writing, creates nothing and removes nothing; the header rule is the one
// WriteProxyFile applies (readOwnProxyFile), not a second copy of it.

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// ProxyFileState says what a read-only look at <dir>/proxy.pac found.
type ProxyFileState string

const (
	// ProxyFileAbsent: nothing is at that name.
	ProxyFileAbsent ProxyFileState = "absent"
	// ProxyFileOwn: a regular file whose first line is this installation's header.
	ProxyFileOwn ProxyFileState = "own"
	// ProxyFileForeign: something is there that WriteProxyFile would refuse to replace
	// (another installation's file, a hand-written file, a link, a directory, a file too
	// large to be one this tool wrote); the returned error says which.
	ProxyFileForeign ProxyFileState = "foreign"
)

// CheckProxyFile looks at <dir>/proxy.pac without writing, creating or removing
// anything and without following a link. An error with state "" means the look itself
// could not be made (the folder or the file could not be read): nothing is known.
func CheckProxyFile(dir, installationID string) (ProxyFileState, error) {
	st, _, err := lookProxyFile(dir, installationID)
	return st, err
}

// ProxyFileContent says how this installation's proxy.pac compares with the
// configuration.
type ProxyFileContent string

const (
	// ProxyFileCurrent: the file's bytes equal what the configuration renders now.
	ProxyFileCurrent ProxyFileContent = "current"
	// ProxyFileStale: the file's bytes differ from what the configuration renders now.
	ProxyFileStale ProxyFileContent = "stale"
	// ProxyFileUnwanted: the file is there but the configuration has no proxy section.
	ProxyFileUnwanted ProxyFileContent = "unwanted"
)

// CompareProxyFile is CheckProxyFile plus, for this installation's file, a comparison
// with ProxyFile(), the one renderer (nothing is rendered a second way, and nothing is
// written). The content is "" unless the state is ProxyFileOwn. A configuration whose
// proxy section is present but cannot be rendered is reported as an error with state
// ProxyFileOwn and no content.
func (f *File) CompareProxyFile(dir string) (ProxyFileState, ProxyFileContent, error) {
	st, data, err := lookProxyFile(dir, f.InstallationID)
	if st != ProxyFileOwn {
		return st, "", err
	}
	if f.Proxy.empty() && !f.proxyPresent {
		return st, ProxyFileUnwanted, nil
	}
	want, err := f.ProxyFile()
	if err != nil {
		return st, "", err
	}
	if string(data) == want {
		return st, ProxyFileCurrent, nil
	}
	return st, ProxyFileStale, nil
}

// lookProxyFile is the read-only look; it also returns the bytes of this
// installation's own file.
func lookProxyFile(dir, installationID string) (ProxyFileState, []byte, error) {
	rh, err := os.OpenRoot(dir)
	if err != nil {
		return "", nil, err
	}
	defer rh.Close()
	fi, err := rh.Lstat(ProxyFileName)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ProxyFileAbsent, nil, nil
		}
		return "", nil, err
	}
	if !fi.Mode().IsRegular() {
		return ProxyFileForeign, nil, errors.New(filepath.Join(dir, ProxyFileName) + " is not a regular file (a link or a folder is never followed)")
	}
	// Can it be read at all? A file that cannot be read is unknown, not foreign.
	fh, err := rh.OpenFile(ProxyFileName, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", nil, err
	}
	fh.Close()
	data, err := readOwnProxyFile(rh, installationID)
	if err != nil {
		return ProxyFileForeign, nil, errors.New(filepath.Join(dir, ProxyFileName) + " " + err.Error())
	}
	return ProxyFileOwn, data, nil
}
