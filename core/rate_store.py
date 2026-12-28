import json
import os
import re
import threading
import time

from limits.storage import MemoryStorage, Storage

from core import env
from core.env import logger
from core import locks
from core.locks import file_lock

SCHEME = 'tmshared://'
MAX_KEYS = 10000
MAX_KEPT = 200
KEPT_KEY = re.compile(r'LIMITER/(account/(login|otp)-failures|traefik-restart/all/(host|agent/[^/]+))/\d+/\d+/[a-z]+')


class SharedStorage(Storage):
    STORAGE_SCHEME = ['tmshared']

    def __init__(self, uri=None, wrap_exceptions=False, **options):
        super().__init__(uri, wrap_exceptions=wrap_exceptions, **options)
        self._memory = MemoryStorage()
        self._memory_lock = threading.Lock()
        self._failed = False

    @property
    def base_exceptions(self):
        return OSError

    def _path(self):
        return os.path.join(env.CONFIG_DIR, '.rate_limits.json')

    def _read(self):
        try:
            with open(self._path(), encoding='utf-8') as fh:
                data = json.load(fh)
        except FileNotFoundError:
            return {}
        except ValueError:
            return {}
        if not isinstance(data, dict):
            return {}
        now = time.time()
        out = {}
        for key, value in data.items():
            try:
                count, expires = int(value[0]), float(value[1])
            except (TypeError, ValueError, IndexError, KeyError):
                continue
            if expires > now:
                out[str(key)] = [count, expires]
        return out

    def _write(self, data):
        if len(data) > MAX_KEYS:
            def order(kv):
                return kv[1][0], kv[1][1]
            kept = dict(sorted(((k, v) for k, v in data.items() if KEPT_KEY.fullmatch(k)), key=order)[-MAX_KEPT:])
            rest = sorted(((k, v) for k, v in data.items() if not KEPT_KEY.fullmatch(k)), key=order)
            room = max(0, MAX_KEYS - len(kept))
            data = dict(rest[len(rest) - room:] if room else [])
            data.update(kept)
        path = self._path()
        tmp  = f"{path}.tmp.{os.getpid()}.{threading.get_ident()}"
        try:
            with locks.open_new(tmp, 'w', encoding='utf-8') as fh:
                json.dump(data, fh, separators=(',', ':'))
            os.replace(tmp, path)
        except OSError:
            try:
                os.unlink(tmp)
            except OSError:
                pass
            raise

    def _shared(self, op, fallback, locked=True):
        try:
            if locked:
                with file_lock(self._path()):
                    result = op()
            else:
                result = op()
        except OSError as e:
            if not self._failed:
                self._failed = True
                logger.warning(f"Rate limits are counted per worker until {self._path()} is writable: {e}")
            return fallback()
        if self._failed:
            self._failed = False
            logger.info("Rate limits are shared between workers again")
        return result

    def incr(self, key, expiry, amount=1):
        return self.incr_expires(key, expiry, amount)[0]

    def incr_expires(self, key, expiry, amount=1):
        def op():
            data = self._read()
            count, expires = data.get(key, [0, time.time() + expiry])
            count = max(0, count + amount) if amount < 0 else count + amount
            data[key] = [count, expires]
            self._write(data)
            return count, expires

        def memory():
            count = self._memory_incr(key, expiry, amount)
            return count, self._memory.get_expiry(key)
        return self._shared(op, memory)

    def _memory_incr(self, key, expiry, amount):
        if amount >= 0:
            return self._memory.incr(key, expiry, amount)
        with self._memory_lock:
            current = self._memory.get(key)
            taken = min(-amount, max(0, current))
            if taken:
                self._memory.storage[key] -= taken
            return self._memory.get(key)

    def give_back(self, key, expires):
        def op():
            data = self._read()
            entry = data.get(key)
            if not entry or entry[1] != expires or entry[0] <= 0:
                return False
            data[key] = [entry[0] - 1, entry[1]]
            self._write(data)
            return True

        def memory():
            with self._memory_lock:
                if self._memory.get(key) <= 0 or self._memory.get_expiry(key) != expires:
                    return False
                self._memory.storage[key] -= 1
                return True
        return self._shared(op, memory)

    def release(self, key, expires):
        def op():
            data = self._read()
            entry = data.get(key)
            if not entry or entry[1] != expires or entry[0] <= 0:
                return False
            if entry[0] == 1:
                del data[key]
            else:
                data[key] = [entry[0] - 1, entry[1]]
            if data:
                self._write(data)
            else:
                try:
                    os.unlink(self._path())
                except FileNotFoundError:
                    pass
            return True

        def memory():
            with self._memory_lock:
                if self._memory.get(key) <= 0 or self._memory.get_expiry(key) != expires:
                    return False
                if self._memory.get(key) == 1:
                    self._memory.clear(key)
                else:
                    self._memory.storage[key] -= 1
                return True
        if self._failed:
            return memory()
        return self._shared(op, memory)

    def get(self, key):
        if self._failed:
            return self._memory.get(key)
        return self._shared(lambda: self._read().get(key, [0, 0])[0],
                            lambda: self._memory.get(key), locked=False)

    def get_expiry(self, key):
        if self._failed:
            return self._memory.get_expiry(key)
        return self._shared(lambda: self._read().get(key, [0, time.time()])[1],
                            lambda: self._memory.get_expiry(key), locked=False)

    def check(self):
        return True

    def clear(self, key):
        self.clear_prefix(key, exact=True)

    def clear_prefix(self, prefix, exact=False):
        def op():
            data = self._read()
            keep = {k: v for k, v in data.items()
                    if not (k == prefix if exact else k.startswith(prefix))}
            if len(keep) != len(data):
                self._write(keep)
        for key in list(self._memory.storage):
            if key == prefix if exact else key.startswith(prefix):
                self._memory.clear(key)
        self._shared(op, lambda: None)

    def reset(self):
        def op():
            count = len(self._read())
            self._write({})
            return count
        self._memory.reset()
        return self._shared(op, lambda: 0)
