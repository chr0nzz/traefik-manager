from json.encoder import encode_basestring_ascii

READ_CHUNK = 65536
MAX_BYTES = 20 * 1024 * 1024


def tail_lines(path: str, limit: int, max_bytes: int = None) -> list:
    if max_bytes is None:
        max_bytes = MAX_BYTES
    out = []
    state = {'used': 0, 'done': limit < 1}

    def emit(raw: bytes) -> None:
        if not raw.strip():
            return
        line = raw.decode('utf-8', errors='replace').rstrip()
        cost = len(encode_basestring_ascii(line)) - 2
        if state['used'] + cost > max_bytes:
            state['done'] = True
            return
        state['used'] += cost
        out.append(line)
        if len(out) >= limit:
            state['done'] = True

    with open(path, 'rb') as f:
        pos = f.seek(0, 2)
        carry = []
        carry_len = 0
        while pos > 0 and not state['done']:
            size = min(READ_CHUNK, pos)
            pos -= size
            f.seek(pos)
            block = f.read(size)
            cut = block.rfind(b'\n')
            if cut < 0:
                carry.append(block)
                carry_len += len(block)
                if carry_len > max_bytes:
                    state['done'] = True
                continue
            carry.append(block[cut + 1:])
            emit(b''.join(reversed(carry)))
            end = cut
            while not state['done']:
                start = block.rfind(b'\n', 0, end)
                if start < 0:
                    break
                emit(block[start + 1:end])
                end = start
            carry = [block[:end]]
            carry_len = end
        if not state['done'] and carry_len:
            emit(b''.join(reversed(carry)))
    out.reverse()
    return out
