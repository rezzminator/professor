package engineaccount_test

import (
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

func TestOwnsTrustsThePairBothWaysAndNoThirdUID(t *testing.T) {
	pair := &engineaccount.Pair{Account: engineaccount.Account{Name: "a", UID: 1002, GID: 1002}, LaunchUID: 1000}
	for _, test := range []struct {
		name       string
		pair       *engineaccount.Pair
		owner, uid int
		want       bool
	}{
		{"no pair, same uid", nil, 1000, 1000, true},
		{"no pair, other uid", nil, 1000, 1002, false},
		{"launching user owns the account's", pair, 1000, 1002, true},
		{"account owns the launching user's", pair, 1002, 1000, true},
		{"launching user, third uid", pair, 1000, 1003, false},
		{"third owner, account uid", pair, 1003, 1002, false},
	} {
		use(t, test.pair)
		if got := engineaccount.Owns(test.owner, test.uid); got != test.want {
			t.Errorf("%s: Owns(%d, %d) = %t, want %t", test.name, test.owner, test.uid, got, test.want)
		}
	}
}

func TestLaunchUIDAndPrivateModesFollowThePair(t *testing.T) {
	self := os.Getuid()
	for _, test := range []struct {
		name    string
		pair    *engineaccount.Pair
		launch  int
		trusted bool
		mode    fs.FileMode
		group   int
		file    fs.FileMode
	}{
		{"no pair", nil, self, false, 0o700, -1, 0o600},
		{
			"running as the account",
			&engineaccount.Pair{Account: engineaccount.Account{UID: self, GID: 77}, LaunchUID: self + 5},
			self + 5, true, 0o770, 77, 0o660,
		},
		{
			"running as the launching user",
			&engineaccount.Pair{Account: engineaccount.Account{UID: self + 5, GID: 77}, LaunchUID: self},
			self, true, 0o770, 77, 0o660,
		},
		{
			"running as a third uid",
			&engineaccount.Pair{Account: engineaccount.Account{UID: self + 5, GID: 77}, LaunchUID: self + 6},
			self, false, 0o700, -1, 0o600,
		},
	} {
		use(t, test.pair)
		mode, group := engineaccount.PrivateDir()
		got := []any{
			engineaccount.LaunchUID(),
			engineaccount.Trusted(self + 5),
			mode,
			group,
			engineaccount.PrivateFile(),
		}
		want := []any{test.launch, test.trusted, test.mode, test.group, test.file}
		for index := range want {
			if got[index] != want[index] {
				t.Errorf(
					"%s: LaunchUID, Trusted(self+5), PrivateDir, PrivateFile = %v, want %v",
					test.name,
					got,
					want,
				)
				break
			}
		}
		if !engineaccount.Trusted(self) {
			t.Errorf("%s: Trusted(own uid) = false", test.name)
		}
	}
}

// modeInfo is a file of mode and group gid, the FileInfo Exposed and Leaks read.
type modeInfo struct {
	fs.FileInfo
	mode fs.FileMode
	gid  uint32
}

func (info modeInfo) Mode() fs.FileMode { return info.mode }
func (info modeInfo) Sys() any          { return &syscall.Stat_t{Gid: info.gid} }

func TestExposedAndLeaksAllowOnlyTheAccountsGroup(t *testing.T) {
	self := os.Getuid()
	member := &engineaccount.Pair{Account: engineaccount.Account{UID: self + 5, GID: 77}, LaunchUID: self}
	third := &engineaccount.Pair{Account: engineaccount.Account{UID: self + 5, GID: 77}, LaunchUID: self + 6}
	for _, test := range []struct {
		name          string
		pair          *engineaccount.Pair
		mode          fs.FileMode
		gid           uint32
		exposed, leak bool
	}{
		{"no pair, owner only", nil, 0o700, 77, false, false},
		{"no pair, group read", nil, 0o740, 77, false, true},
		{"no pair, group write", nil, 0o720, 77, true, true},
		{"pair, the account's group", member, 0o770, 77, false, false},
		{"pair, another group's write", member, 0o770, 78, true, true},
		{"pair, another group's read", member, 0o740, 78, false, true},
		{"pair, other read", member, 0o704, 77, false, true},
		{"pair, other write", member, 0o772, 77, true, true},
		{"third uid, the account's group", third, 0o770, 77, true, true},
	} {
		use(t, test.pair)
		info := modeInfo{mode: fs.ModeDir | test.mode, gid: test.gid}
		if exposed, leak := engineaccount.Exposed(info), engineaccount.Leaks(info); exposed != test.exposed ||
			leak != test.leak {
			t.Errorf("%s: Exposed, Leaks(%o gid %d) = %t, %t, want %t, %t",
				test.name, test.mode, test.gid, exposed, leak, test.exposed, test.leak)
		}
	}
}

func TestTmuxGranteeIsThePairsOtherUser(t *testing.T) {
	self := os.Getuid()
	t.Cleanup(engineaccount.UseLookupID(func(id string) (*user.User, error) {
		if id == strconv.Itoa(self+5) {
			return &user.User{Username: "launcher", Uid: id}, nil
		}
		return nil, user.UnknownUserIdError(self + 9)
	}))
	for _, test := range []struct {
		name string
		pair *engineaccount.Pair
		want string
		err  string
	}{
		{"no pair", nil, "", ""},
		{"refusing pair", engineaccount.Refusing(errors.New("no account"), "/bin/pfm"), "", ""},
		{
			"running as the launching user",
			&engineaccount.Pair{Account: engineaccount.Account{Name: "pfm-agent", UID: self + 5}, LaunchUID: self},
			"pfm-agent", "",
		},
		{
			"running as the account",
			&engineaccount.Pair{Account: engineaccount.Account{Name: "pfm-agent", UID: self}, LaunchUID: self + 5},
			"launcher", "",
		},
		{
			"running as the account, launching user unknown",
			&engineaccount.Pair{Account: engineaccount.Account{Name: "pfm-agent", UID: self}, LaunchUID: self + 9},
			"", "launching user uid " + strconv.Itoa(self+9) + ": user: unknown userid " + strconv.Itoa(self+9),
		},
		{
			"running as a third uid",
			&engineaccount.Pair{Account: engineaccount.Account{Name: "pfm-agent", UID: self + 5}, LaunchUID: self + 6},
			"", "",
		},
	} {
		use(t, test.pair)
		got, err := engineaccount.TmuxGrantee()
		gotErr := ""
		if err != nil {
			gotErr = err.Error()
		}
		if got != test.want || gotErr != test.err {
			t.Errorf("%s: TmuxGrantee() = %q, %q; want %q, %q", test.name, got, gotErr, test.want, test.err)
		}
	}
}

func TestShareSocketOpensOnlyTheLaunchingUsersSocketToTheAccount(t *testing.T) {
	self, group := os.Getuid(), os.Getgid()
	for _, test := range []struct {
		name string
		pair *engineaccount.Pair
		want fs.FileMode
	}{
		{"no pair", nil, 0o600},
		{
			"running as the launching user",
			&engineaccount.Pair{Account: engineaccount.Account{Name: "pfm-agent", UID: self + 5, GID: group}, LaunchUID: self},
			0o660,
		},
		{
			"running as the account",
			&engineaccount.Pair{Account: engineaccount.Account{Name: "pfm-agent", UID: self, GID: group}, LaunchUID: self + 5},
			0o600,
		},
	} {
		use(t, test.pair)
		socket := filepath.Join(t.TempDir(), "herdr.sock")
		if err := os.WriteFile(socket, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(socket, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := engineaccount.ShareSocket(socket); err != nil {
			t.Fatalf("%s: ShareSocket(%s) = %v", test.name, socket, err)
		}
		info, err := os.Lstat(socket)
		if err != nil {
			t.Fatal(err)
		}
		gid := int(info.Sys().(*syscall.Stat_t).Gid)
		if info.Mode().Perm() != test.want || gid != group {
			t.Errorf(
				"%s: %s mode %v group %d, want %v group %d",
				test.name,
				socket,
				info.Mode().Perm(),
				gid,
				test.want,
				group,
			)
		}
	}
	use(
		t,
		&engineaccount.Pair{
			Account:   engineaccount.Account{Name: "pfm-agent", UID: self + 5, GID: group},
			LaunchUID: self,
		},
	)
	link := filepath.Join(t.TempDir(), "link.sock")
	if err := os.Symlink("/nonexistent", link); err != nil {
		t.Fatal(err)
	}
	want := "share " + link + " with pfm-agent: not a socket or file of its own"
	if err := engineaccount.ShareSocket(link); err == nil || err.Error() != want {
		t.Errorf("ShareSocket(symlink) = %v, want %q", err, want)
	}
}
