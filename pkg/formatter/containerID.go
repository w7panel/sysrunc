package formatter

import "strings"

type ContainerID struct {
	ID string
}

func (cid ContainerID) ShortID() string {
	id := cid.ID
	if _, suffix, ok := strings.Cut(id, ":"); ok {
		id = suffix
	}
	if len(id) > 12 {
		id = id[:12]
	}
	return id
}

func (cid ContainerID) String() string {
	return cid.ShortID()
}
