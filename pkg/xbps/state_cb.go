package xbps

import "fmt"

// CbState is xbps_state_t: what the library is doing when it calls the
// state callback. The order is upstream's.
type CbState int

const (
	CbStateUnknown                CbState = iota // XBPS_STATE_UNKNOWN
	CbStateTransDownload                         // XBPS_STATE_TRANS_DOWNLOAD
	CbStateTransVerify                           // XBPS_STATE_TRANS_VERIFY
	CbStateTransFiles                            // XBPS_STATE_TRANS_FILES
	CbStateTransRun                              // XBPS_STATE_TRANS_RUN
	CbStateTransConfigure                        // XBPS_STATE_TRANS_CONFIGURE
	CbStateTransFail                             // XBPS_STATE_TRANS_FAIL
	CbStateDownload                              // XBPS_STATE_DOWNLOAD
	CbStateVerify                                // XBPS_STATE_VERIFY
	CbStateFiles                                 // XBPS_STATE_FILES
	CbStateRemove                                // XBPS_STATE_REMOVE
	CbStateRemoveDone                            // XBPS_STATE_REMOVE_DONE
	CbStateRemoveFile                            // XBPS_STATE_REMOVE_FILE
	CbStateRemoveFileObsolete                    // XBPS_STATE_REMOVE_FILE_OBSOLETE
	CbStatePurge                                 // XBPS_STATE_PURGE
	CbStatePurgeDone                             // XBPS_STATE_PURGE_DONE
	CbStateReplace                               // XBPS_STATE_REPLACE
	CbStateInstall                               // XBPS_STATE_INSTALL
	CbStateInstallDone                           // XBPS_STATE_INSTALL_DONE
	CbStateUpdate                                // XBPS_STATE_UPDATE
	CbStateUpdateDone                            // XBPS_STATE_UPDATE_DONE
	CbStateUnpack                                // XBPS_STATE_UNPACK
	CbStateConfigure                             // XBPS_STATE_CONFIGURE
	CbStateConfigFile                            // XBPS_STATE_CONFIG_FILE
	CbStateReposync                              // XBPS_STATE_REPOSYNC
	CbStateVerifyFail                            // XBPS_STATE_VERIFY_FAIL
	CbStateFilesFail                             // XBPS_STATE_FILES_FAIL
	CbStateDownloadFail                          // XBPS_STATE_DOWNLOAD_FAIL
	CbStateRemoveFail                            // XBPS_STATE_REMOVE_FAIL
	CbStateRemoveFileFail                        // XBPS_STATE_REMOVE_FILE_FAIL
	CbStateRemoveFileHashFail                    // XBPS_STATE_REMOVE_FILE_HASH_FAIL
	CbStateRemoveFileObsoleteFail                // XBPS_STATE_REMOVE_FILE_OBSOLETE_FAIL
	CbStatePurgeFail                             // XBPS_STATE_PURGE_FAIL
	CbStateConfigureFail                         // XBPS_STATE_CONFIGURE_FAIL
	CbStateConfigFileFail                        // XBPS_STATE_CONFIG_FILE_FAIL
	CbStateUpdateFail                            // XBPS_STATE_UPDATE_FAIL
	CbStateUnpackFail                            // XBPS_STATE_UNPACK_FAIL
	CbStateReposyncFail                          // XBPS_STATE_REPOSYNC_FAIL
	CbStateConfigureDone                         // XBPS_STATE_CONFIGURE_DONE
	CbStateRepoKeyImport                         // XBPS_STATE_REPO_KEY_IMPORT
	CbStateInvalidDep                            // XBPS_STATE_INVALID_DEP
	CbStateUnpackFilePreserved                   // XBPS_STATE_UNPACK_FILE_PRESERVED
	CbStatePkgdb                                 // XBPS_STATE_PKGDB
	CbStatePkgdbDone                             // XBPS_STATE_PKGDB_DONE
	CbStateTransAddpkg                           // XBPS_STATE_TRANS_ADDPKG
	CbStateAltgroupAdded                         // XBPS_STATE_ALTGROUP_ADDED
	CbStateAltgroupRemoved                       // XBPS_STATE_ALTGROUP_REMOVED
	CbStateAltgroupSwitched                      // XBPS_STATE_ALTGROUP_SWITCHED
	CbStateAltgroupLinkAdded                     // XBPS_STATE_ALTGROUP_LINK_ADDED
	CbStateAltgroupLinkRemoved                   // XBPS_STATE_ALTGROUP_LINK_REMOVED
)

// StateCbData is struct xbps_state_cb_data.
type StateCbData struct {
	State CbState
	Err   int    // an errno or fetch error code, 0 when not an error
	Arg   string // what the state is about: a package, a URL, a key fingerprint
	Desc  string // a message for the user, may be empty
}

// setCbState is xbps_set_cb_state(): tell the client, and return its
// answer. Without a callback the answer is 0, which every question the
// library asks reads as "no".
func (h *Handle) setCbState(state CbState, err int, arg, format string, a ...any) int {
	if h.StateCb == nil {
		return 0
	}
	d := StateCbData{State: state, Err: err, Arg: arg}
	if format != "" {
		d.Desc = fmt.Sprintf(format, a...)
	}
	return h.StateCb(d)
}
