package yaml

func CountNodes(in []byte, limit int) (n int, ok bool) {
	p := newParser(in)
	defer p.destroy()
	for {
		if !yaml_parser_parse(&p.parser, &p.event) || p.parser.error != yaml_NO_ERROR {
			return n, false
		}
		t := p.event.typ
		yaml_event_delete(&p.event)
		p.event.typ = yaml_NO_EVENT
		switch t {
		case yaml_STREAM_END_EVENT:
			return n, true
		case yaml_DOCUMENT_START_EVENT, yaml_SCALAR_EVENT, yaml_SEQUENCE_START_EVENT, yaml_MAPPING_START_EVENT, yaml_ALIAS_EVENT:
			n++
			if n > limit {
				return n, false
			}
		}
	}
}
