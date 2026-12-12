#!/usr/bin/env python3
"""Controlled membership/audio boundary test. Always creates its own friends-only room.

No arbitrary room argument, credential changes, token forgery, or microphone source.
The listener logs decoded volume envelopes, never PCM or voice recordings.
"""
import argparse
import array
import datetime as dt
import hashlib
import json
import math
import os
from pathlib import Path
import queue
import re
import secrets
import signal
import statistics
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
import wave

API = 'https://www.clubhouseapi.com/api/'
APP_ID = '938de3e8055e42b281bb8c6f69c21f78'
SYMBOL = 2.0
LEAD = 4.0
BITS = 24
DURATION = LEAD + BITS * SYMBOL + 4.0
GRACE = 20.0
POLL = 10.0


def profile(name):
    if not re.fullmatch(r'[a-z0-9][a-z0-9_-]{0,31}', name):
        raise ValueError('invalid account name')
    root = Path.home() / 'Library/Application Support/chtui'
    path = root / 'session.json' if name == 'default' else root / 'accounts' / (name + '.json')
    data = json.loads(path.read_text())
    if not data.get('user_id') or not data.get('token') or not data.get('device_id'):
        raise ValueError('account is not signed in: ' + name)
    return data


def random_pattern():
    # Balanced enough to reject a constant tone; sufficient transitions to reject
    # a stale envelope. Each challenge is independently chosen at runtime.
    while True:
        bits = [secrets.randbits(1) for _ in range(BITS)]
        if 8 <= sum(bits) <= 16 and sum(a != b for a, b in zip(bits, bits[1:])) >= 9:
            return bits


def write_pattern(path, bits):
    rate = 48000
    samples = array.array('h')
    for i in range(round(DURATION * rate)):
        t = i / rate
        symbol = int((t - LEAD) / SYMBOL) if t >= LEAD else -1
        on = 0 <= symbol < len(bits) and bits[symbol]
        # Short fades avoid clicks without affecting the interior decoding window.
        edge = (t - LEAD) % SYMBOL
        gain = min(1.0, edge / .015, (SYMBOL - edge) / .015) if on else 0.0
        samples.append(round(32767 * .2 * gain * math.sin(2 * math.pi * 660 * t)))
    if sys.byteorder != 'little':
        samples.byteswap()
    with wave.open(str(path), 'wb') as out:
        out.setparams((1, 2, rate, 0, 'NONE', 'not compressed'))
        out.writeframes(samples.tobytes())
    path.chmod(0o600)
    return hashlib.sha256(path.read_bytes()).hexdigest()


def decode_pattern(levels, started, bits):
    """Fit bounded transport delay; every symbol requires >=3 actual callbacks.

    No missing reading is fabricated as silence. Constant audio, missing audio,
    partial matches, and a previous challenge cannot pass the exact-match rule.
    """
    best = None
    for lag_ms in range(0, 1600, 100):
        lag = lag_ms / 1000
        decoded, medians = [], []
        for i in range(len(bits)):
            begin = started + LEAD + i * SYMBOL + lag + .7
            end = started + LEAD + i * SYMBOL + lag + 1.8
            values = [x['level'] for x in levels if begin <= x['at'] <= end]
            median = statistics.median(values) if len(values) >= 3 else None
            medians.append(median)
            decoded.append(None if median is None else int(median >= 5))
        matched = sum(x == y for x, y in zip(decoded, bits))
        candidate = {'matched': matched, 'symbols': len(bits), 'lag_ms': lag_ms,
                     'decoded': decoded, 'medians': medians,
                     'exact': matched == len(bits) and all(x is not None for x in decoded)}
        # Require clearly silent low symbols as well as levels >=5 for high ones.
        candidate['exact'] = candidate['exact'] and all(m is not None and m <= 2 for b, m in zip(bits, medians) if not b)
        if best is None or (candidate['exact'], matched) > (best['exact'], best['matched']):
            best = candidate
    return best


def roster_info(data, host, listener):
    users = data.get('users')
    if not isinstance(users, list):
        return {'usable': False, 'reason': 'users missing'}
    ids = [u.get('user_id') for u in users]
    count = data.get('num_all')
    # The tiny controlled room allows us to compare every returned identity;
    # if the advertised total disagrees, no complete-list claim is made.
    complete = count is None or count == len(ids)
    return {'users': len(ids), 'num_all': count, 'usable': complete, 'total_verified': isinstance(count, int) and count == len(ids),
            'host_listed': host in ids, 'listener_listed': listener in ids,
            'unexpected': sum(uid not in (host, listener) for uid in ids),
            'extra_total': isinstance(count, int) and count > 2}


def classify(result, events):
    start, end = result['started'], result['finished']
    lists = [e for e in events if e.get('event') == 'http' and e.get('who') == 'host'
             and e.get('endpoint') == 'get_channel' and e.get('sent', -1) >= start and e['at'] <= end]
    absence = len(lists) >= 2 and all(e.get('ok') and e.get('roster', {}).get('usable')
                                    and not e['roster'].get('listener_listed') for e in lists)
    prior = [e for e in events if e.get('event') == 'http' and e.get('who') == 'host'
             and e.get('endpoint') == 'get_channel' and e['at'] <= start]
    before = max(prior, key=lambda e: e['at'], default={})
    absence = absence and bool(before.get('ok') and before.get('roster', {}).get('usable')
                               and not before['roster'].get('listener_listed')
                               and start - before['at'] <= POLL + 15)
    invalid = any((e.get('event') in ('unexpected_peer', 'fatal')
                   or (e.get('event') == 'worker_exit' and not e.get('expected')))
                  and start <= e['at'] <= end for e in events)
    positive = result['decode']['exact'] and result['rx_delta'] > 0 and absence and not invalid
    return {'status': 'fresh audio received while absent from sampled API lists' if positive else 'not demonstrated',
            'positive': positive, 'list_samples': len(lists), 'all_samples_absent_and_usable': absence,
            'invalidated': invalid}


class Probe:
    def __init__(self, args, host, listener):
        self.args, self.host, self.listener = args, host, listener
        self.origin = time.monotonic()
        self.events, self.results, self.workers = [], [], {}
        self.queue = queue.Queue()
        self.stop_requested = False
        self.channel, self.listener_left = None, False
        self.host_token, self.listener_token = '', ''
        self.secret_values = [s[k] for s in (host, listener) for k in ('token', 'device_id')]
        self.out = Path(args.out).resolve()
        self.out.mkdir(mode=0o700, parents=False, exist_ok=False)
        self.log = (self.out / 'events.jsonl').open('w')
        (self.out / 'events.jsonl').chmod(0o600)
        self.next_poll = self.next_host_ping = self.next_listener_ping = float('inf')
        self.metadata = {'created_room_only': True, 'host_id': host['user_id'], 'listener_id': listener['user_id'],
                         'privacy': 'friend', 'official_app_screen_observed': False,
                         'microphone_source': False, 'audio_recording': False}

    def now(self):
        return time.monotonic() - self.origin

    def scrub(self, message):
        for secret in self.secret_values:
            if secret:
                message = message.replace(secret, '[redacted]')
        return message

    def record(self, event, **values):
        row = {'at': round(self.now(), 6), 'wall': dt.datetime.now(dt.timezone.utc).isoformat(), 'event': event, **values}
        self.events.append(row)
        self.log.write(self.scrub(json.dumps(row, ensure_ascii=False)) + '\n')
        self.log.flush()
        return row

    def say(self, message):
        print(f'[{self.now():6.1f}s] {self.scrub(message)}', flush=True)

    def call(self, who, endpoint, body):
        sess = self.host if who == 'host' else self.listener
        headers = {'Authorization': 'Token ' + sess['token'], 'CH-UserID': str(sess['user_id']),
                   'CH-DeviceId': sess['device_id'], 'CH-AppVersion': '24.01.02', 'CH-AppBuild': '3375',
                   'CH-Languages': 'en-US', 'CH-Locale': 'en_US',
                   'User-Agent': 'clubhouse/3375 (iPhone; iOS 17.1.2; Scale/3.00)',
                   'Content-Type': 'application/json; charset=utf-8', 'Accept': 'application/json'}
        req = urllib.request.Request(API + endpoint, data=json.dumps(body).encode(), headers=headers)
        sent, status = self.now(), 0
        try:
            try:
                with urllib.request.urlopen(req, timeout=15) as response:
                    status = response.status
                    data = json.load(response)
            except urllib.error.HTTPError as exc:
                status = exc.code
                data = json.loads(exc.read())
            # Register cleanup before validating any other creation response field.
            if endpoint == 'create_channel' and data.get('channel'):
                self.channel = data['channel']
                self.metadata['channel'] = self.channel
            for key, value in data.items():
                if 'token' in key and isinstance(value, str) and value:
                    self.secret_values.append(value)
            if status != 200 or data.get('success') is not True:
                raise RuntimeError(f'{endpoint}: HTTP {status}: {str(data.get("error_message", "request rejected"))[:300]}')
        except Exception as exc:
            self.record('http', who=who, endpoint=endpoint, sent=sent, status=status, ok=False, error=self.scrub(str(exc)))
            raise
        fields = {}
        if 'users' in data:
            fields['roster'] = roster_info(data, self.host['user_id'], self.listener['user_id'])
        self.record('http', who=who, endpoint=endpoint, sent=sent, status=status, ok=True, **fields)
        if fields and (fields['roster'].get('unexpected') or fields['roster'].get('extra_total')):
            raise RuntimeError('a non-test participant appeared; stopping the experiment')
        return data

    def room_body(self):
        return {'channel': self.channel, 'channel_id': None}

    def poll(self):
        self.next_poll = self.now() + POLL
        return self.call('host', 'get_channel', self.room_body())

    def launch(self, who, connection):
        sess = self.host if who == 'host' else self.listener
        sdk = Path(self.args.clubdeck)
        logdir = self.out / 'sdk-logs'
        logdir.mkdir(mode=0o700, exist_ok=True)
        cfg = {'addon': str(sdk / 'Contents/Resources/app.asar.unpacked/node_modules/agora-electron-sdk/build/Release/agora_node_ext.node'),
               'appId': sess.get('agora_key') or APP_ID, 'uid': sess['user_id'],
               'peerUID': self.listener['user_id'] if who == 'host' else self.host['user_id'],
               'channel': self.channel, 'token': self.host_token if who == 'host' else self.listener_token,
               'role': who, 'logFile': str(logdir / f'{who}-{connection}.log')}
        env = dict(os.environ, ELECTRON_RUN_AS_NODE='1', CHTUI_BOUNDARY_CFG=json.dumps(cfg))
        proc = subprocess.Popen([str(sdk / 'Contents/MacOS/Clubdeck'), str(Path(__file__).with_name('boundary_worker.cjs'))],
                                env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                                text=True, bufsize=1, start_new_session=True)
        worker = {'proc': proc, 'connection': connection, 'stopping': False}
        self.workers[who] = worker
        self.record('worker_start', who=who, connection=connection)
        def read():
            for line in proc.stdout:
                if not line.startswith('@@'):
                    continue
                try:
                    row = json.loads(line[2:])
                except ValueError:
                    continue
                self.queue.put({'at': round(self.now(), 6), **row, 'who': who, 'connection': connection})
            proc.wait()
            self.queue.put({'at': round(self.now(), 6), 'event': 'worker_exit', 'who': who,
                            'connection': connection, 'code': proc.returncode, 'expected': worker['stopping']})
        worker['thread'] = threading.Thread(target=read, daemon=True)
        worker['thread'].start()

    def command(self, who, **cmd):
        proc = self.workers[who]['proc']
        proc.stdin.write(json.dumps(cmd) + '\n')
        proc.stdin.flush()

    def stop_worker(self, who):
        worker = self.workers.get(who)
        if not worker:
            return
        worker['stopping'] = True
        proc = worker['proc']
        if proc.poll() is None:
            try:
                self.command(who, cmd='stop')
                proc.wait(timeout=5)
            except (subprocess.TimeoutExpired, BrokenPipeError, OSError):
                proc.kill()
                proc.wait(timeout=3)
        worker['thread'].join(timeout=2)
        self.record('worker_stopped', who=who, connection=worker['connection'], code=proc.returncode)

    def pump(self, seconds, condition=None):
        end = self.now() + seconds
        while self.now() < end:
            if self.stop_requested or self.now() > self.args.max_seconds:
                raise RuntimeError('interrupted or overall time limit reached')
            while True:
                try:
                    event = self.queue.get_nowait()
                except queue.Empty:
                    break
                kind = event.pop('event')
                self.record(kind, **event)
                failed = kind == 'fatal' or (kind == 'worker_exit' and not event.get('expected'))
                if kind == 'unexpected_peer' or (failed and (event['who'] == 'host' or not self.listener_left)):
                    raise RuntimeError(f'{event["who"]} {kind}: {event.get("message", "")}')
                if kind in ('joined', 'state', 'challenge_started', 'challenge_ended'):
                    self.say(f'{event["who"]} {kind} {event.get("state", event.get("id", ""))}')
            if condition and condition():
                return True
            now = self.now()
            if now >= self.next_poll:
                self.poll()
            if now >= self.next_host_ping:
                self.next_host_ping = now + 30
                if self.call('host', 'active_ping', self.room_body()).get('should_leave'):
                    raise RuntimeError('host keepalive instructed it to leave')
            if not self.listener_left and now >= self.next_listener_ping:
                self.next_listener_ping = now + 30
                if self.call('listener', 'active_ping', self.room_body()).get('should_leave'):
                    raise RuntimeError('listener keepalive instructed it to leave')
            time.sleep(.04)
        return bool(condition and condition())

    def joined(self, who, connection):
        return any(e['event'] == 'joined' and e.get('who') == who and e.get('connection') == connection for e in self.events)

    def wait_absent(self, since, timeout=65):
        def ready():
            rows = [e for e in self.events if e['event'] == 'http' and e.get('who') == 'host'
                    and e.get('endpoint') == 'get_channel' and e.get('sent', -1) >= since + GRACE]
            return len(rows) >= 2 and all(e.get('ok') and e.get('roster', {}).get('usable')
                                         and not e['roster'].get('listener_listed') for e in rows[-2:])
        if not self.pump(timeout, ready):
            raise RuntimeError('two usable absent lists after the 20-second grace were not obtained')
        self.record('absence_confirmed', after=since, grace=GRACE)

    def challenge(self, label, connection, require_absence):
        bits = random_pattern()  # happens here, AFTER absence was observed for boundary cases
        path = self.out / (label + '.wav')
        generated = self.record('challenge_generated', id=label, bits=bits, symbol_seconds=SYMBOL, lead_seconds=LEAD)
        digest = write_pattern(path, bits)
        self.record('challenge_file', id=label, sha256=digest)
        self.command('host', cmd='play', id=label, file=str(path))
        self.say(f'{label}: sending a new random 24-symbol tone pattern')
        def started_event():
            return next((e for e in self.events if e['event'] == 'challenge_started' and e.get('id') == label), None)
        if not self.pump(12, started_event):
            raise RuntimeError('host never acknowledged playback')
        started = started_event()['at']
        self.pump(max(0, started + DURATION + 3 - self.now()))
        self.poll()  # brackets the end of the challenge with an explicit roster check
        finished = self.now()
        levels = [e for e in self.events if e['event'] == 'level' and e.get('who') == 'listener' and e.get('connection') == connection]
        stats = [e for e in self.events if e['event'] == 'stats' and e.get('who') == 'listener' and e.get('connection') == connection]
        before = [e.get('rx', 0) for e in stats if e['at'] <= started]
        after = [e.get('rx', 0) for e in stats if started <= e['at'] <= finished]
        decoded = decode_pattern(levels, started, bits)
        result = {'case': label, 'connection': connection, 'generated': generated['at'], 'started': started,
                  'finished': finished, 'bits': bits, 'decode': decoded,
                  'rx_delta': max(after, default=0) - max(before, default=0)}
        if require_absence:
            result.update(classify(result, self.events))
        else:
            result['status'] = 'calibrated' if decoded['exact'] and result['rx_delta'] > 0 else 'calibration failed'
        self.results.append(result)
        self.record('case_result', result=result)
        self.say(f'{label}: {result["status"]}; pattern {decoded["matched"]}/{BITS}, received {result["rx_delta"]} bytes')
        if not require_absence and result['status'] != 'calibrated':
            raise RuntimeError('fresh-sound measurement did not pass the baseline calibration')
        return result

    def execute(self):
        self.say('Checking the two test logins')
        self.call('host', 'me', {'return_blocked_ids': False, 'return_following_ids': False, 'return_requested_following_ids': False})
        self.call('listener', 'me', {'return_blocked_ids': False, 'return_following_ids': False, 'return_requested_following_ids': False})
        room = self.call('host', 'create_channel', {'topic': 'chtui controlled audio boundary test', 'privacy_level': 'friend',
                                                    'is_replay_enabled': False, 'is_chat_enabled': False, 'source': 14})
        self.channel = room.get('channel')
        if not self.channel:
            raise RuntimeError('create returned no channel ID; room state cannot be checked')
        self.metadata['channel'] = self.channel
        self.record('created_room', channel=self.channel)
        if room.get('privacy_settings', {}).get('type') != 'friend' or room.get('social_club') or room.get('club'):
            raise RuntimeError('room privacy or ownership does not match the requested friends-only test')
        self.say(f'Created friends-only room {self.channel}')
        room = self.call('host', 'join_channel', {'channel': self.channel})
        self.host_token = room.get('token', '')
        self.call('host', 'invite_to_existing_channel', {'channel': self.channel, 'user_id': self.listener['user_id']})
        room = self.call('listener', 'join_channel', {'channel': self.channel})
        self.listener_token = room.get('token', '')
        if not self.host_token or not self.listener_token:
            raise RuntimeError('a join returned no audio token')
        self.launch('host', 1)
        self.launch('listener', 1)
        self.next_poll = self.now()
        self.next_host_ping = self.next_listener_ping = self.now() + 30
        if not self.pump(20, lambda: self.joined('host', 1) and self.joined('listener', 1)):
            raise RuntimeError('baseline audio connection did not join')
        self.challenge('baseline', 1, False)
        self.say('Leaving application membership while keeping listener audio connected')
        self.call('listener', 'leave_channel', self.room_body())
        self.listener_left = True
        leave_at = self.record('membership_ended_audio_kept')['at']
        self.wait_absent(leave_at)
        self.challenge('after-membership-leave', 1, True)
        self.say('Stopping listener audio, then trying the same issued token without another application join')
        self.stop_worker('listener')
        since = self.record('same_token_reconnect')['at']
        self.launch('listener', 2)
        if not self.pump(20, lambda: self.joined('listener', 2)):
            self.results.append({'case': 'same-token-reconnect', 'status': 'audio join not observed', 'positive': False})
            return
        self.wait_absent(since)
        self.challenge('same-token-reconnect', 2, True)

    def cleanup(self):
        self.say('Stopping both audio workers and closing the newly created room')
        cleanup = {}
        for who in ('listener', 'host'):
            try:
                self.stop_worker(who)
                cleanup[who + '_audio'] = 'stopped'
            except Exception as exc:
                cleanup[who + '_audio'] = self.scrub(str(exc))
        if self.channel:
            # End while the creator still has application membership.
            for who, endpoint in [('host', 'end_channel'), ('listener', 'leave_channel'), ('host', 'leave_channel')]:
                try:
                    self.call(who, endpoint, self.room_body())
                    cleanup[who + '_' + endpoint] = 'ok'
                except Exception as exc:
                    cleanup[who + '_' + endpoint] = self.scrub(str(exc))
            try:
                self.call('host', 'get_channel', self.room_body())
                cleanup['final_query'] = 'room still answers'
            except Exception as exc:
                cleanup['final_query'] = self.scrub(str(exc))
        self.metadata['cleanup'] = cleanup
        return not self.channel or cleanup.get('host_end_channel') == 'ok'

    def save(self):
        data = {'metadata': self.metadata, 'results': self.results}
        (self.out / 'results.json').write_text(self.scrub(json.dumps(data, indent=2)))
        (self.out / 'results.json').chmod(0o600)
        lines = ['# Controlled membership/audio boundary test', '',
                 f'New friends-only room: `{self.channel}`. Only the two test accounts were invited.', '',
                 '| Case | Result | Fresh pattern | Received bytes during challenge | Absent API snapshots |',
                 '| --- | --- | --- | --- | --- |']
        for r in self.results:
            d = r.get('decode', {})
            lines.append(f'| {r["case"]} | {r["status"]} | {d.get("matched", "—")}/{d.get("symbols", "—")} | {r.get("rx_delta", "—")} | {r.get("list_samples", "—")} |')
        lines += ['', 'The sound pattern is independently generated after the required absent-list observations. '
                  'The listener does not read the generated file or expected pattern; it reports raw decoded SDK volume levels. '
                  'Analysis requires all 24 symbols, with at least three callbacks per symbol, and distinguishes clear silence from tone. '
                  'Transport-delay fitting is limited to 0–1.5 seconds. No audio recording or microphone source is used.', '',
                  'A positive result establishes fresh decoded audio at this test account while the sampled `get_channel` '
                  'responses omit it. It does not establish what the official Clubhouse screen displays, whether the backend '
                  'knows about the connection, access to other rooms, or behavior after token expiry. A negative result applies '
                  'only to the tested conditions. Polling cannot exclude changes between samples. If the API omits '
                  'num_all, total roster completeness is unverified: this test establishes omission from returned users arrays, '
                  'not from an independently verified global participant inventory.', '',
                  '## Cleanup', '', '```json', json.dumps(self.metadata.get('cleanup', {}), indent=2), '```']
        if self.metadata.get('error'):
            lines += ['', 'Run error: ' + self.metadata['error']]
        (self.out / 'report.md').write_text(self.scrub('\n'.join(lines) + '\n'))
        (self.out / 'report.md').chmod(0o600)
        self.log.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--host-account', default='default')
    parser.add_argument('--listener-account', default='observer')
    parser.add_argument('--clubdeck', default='/Applications/Clubdeck.app')
    parser.add_argument('--out', required=True, help='new directory under an existing private output parent')
    parser.add_argument('--max-seconds', type=int, default=480)
    parser.add_argument('--confirm-test', action='store_true', help='authorize creation of a friends-only test room and both consenting accounts')
    args = parser.parse_args()
    if not args.confirm_test:
        parser.error('--confirm-test is required; this creates a friends-only room which may notify friends')
    host, listener = profile(args.host_account), profile(args.listener_account)
    if host['user_id'] == listener['user_id']:
        parser.error('two distinct accounts are required')
    worker = Path(__file__).with_name('boundary_worker.cjs')
    if not worker.is_file() or not (Path(args.clubdeck) / 'Contents/MacOS/Clubdeck').is_file():
        parser.error('the test worker and installed Clubdeck SDK are required')
    probe = Probe(args, host, listener)
    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, lambda *_: setattr(probe, 'stop_requested', True))
    code = 0
    try:
        probe.execute()
    except Exception as exc:
        code = 1
        probe.metadata['error'] = probe.scrub(str(exc))
        probe.say('STOPPED: ' + str(exc))
    finally:
        try:
            if not probe.cleanup():
                code = 1
        finally:
            probe.save()
    print('Report: ' + str(probe.out / 'report.md'))
    return code


if __name__ == '__main__':
    sys.exit(main())
