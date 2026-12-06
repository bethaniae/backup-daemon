package lib

func ShortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
