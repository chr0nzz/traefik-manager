package pqlog

type judgement int

const (
	decides judgement = iota
	leftOut
	searchEngine
)

func (e *entry) judged() judgement {
	_, internet := placeOf(e.client)
	status := string(e.status)
	refused := len(status) == 3 && status[0] == '4' && status != "401" && status != "405" && status != "429"
	switch {
	case !internet:
		return decides
	case len(e.router) == 0, refused, named(scanners, e.agent):
		return leftOut
	case named(searchEngines, e.agent):
		return searchEngine
	}
	return decides
}
