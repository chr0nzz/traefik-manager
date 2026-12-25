package command

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

type identity struct {
	uid, gid int
	groups   []int
}

func findIdentity(name, group string, withGroups bool) (identity, error) {
	id := identity{uid: os.Getuid(), gid: os.Getgid()}
	if name != "" {
		n, err := strconv.Atoi(name)
		u, found := user.Lookup(name)
		if err == nil {
			u, found = user.LookupId(name)
		}
		if err != nil {
			if found != nil {
				return id, fmt.Errorf("no user %q", name)
			}
			n, _ = strconv.Atoi(u.Uid)
		}
		id.uid = n
		if withGroups && found == nil {
			names, _ := u.GroupIds()
			for _, g := range names {
				if n, err := strconv.Atoi(g); err == nil {
					id.groups = append(id.groups, n)
				}
			}
		}
	}
	if group != "" {
		n, err := strconv.Atoi(group)
		if err != nil {
			g, err := user.LookupGroup(group)
			if err != nil {
				return id, fmt.Errorf("no group %q", group)
			}
			n, _ = strconv.Atoi(g.Gid)
		}
		id.gid = n
	}
	if id.uid < 0 || id.gid < 0 {
		return id, fmt.Errorf("%d:%d is not a user", id.uid, id.gid)
	}
	return id, nil
}

func become(name, group string, withGroups bool) error {
	id, err := findIdentity(name, group, withGroups)
	if err != nil {
		return err
	}
	if id.uid == os.Getuid() && id.gid == os.Getgid() {
		return nil
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("only root can change to %d:%d", id.uid, id.gid)
	}
	if id.groups == nil {
		id.groups = []int{id.gid}
	}
	if err := syscall.Setgroups(id.groups); err != nil {
		return err
	}
	if err := syscall.Setgid(id.gid); err != nil {
		return err
	}
	return syscall.Setuid(id.uid)
}
