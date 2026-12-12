import importlib.util
import json
from pathlib import Path
import tempfile
import types
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('boundary_probe', Path(__file__).with_name('boundary_probe.py'))
p = importlib.util.module_from_spec(spec)
spec.loader.exec_module(p)
PATTERN = [1,0,1,1,0,0,1,0,1,0,0,1,1,0,1,0,1,1,0,0,1,0,0,1]


def levels(bits, lag=.4):
    samples = []
    for tick in range(300):
        at = tick * .2
        i = int((at - p.LEAD - lag) / p.SYMBOL) if at >= p.LEAD + lag else -1
        value = 35 if 0 <= i < len(bits) and bits[i] else 0
        samples.append({'at': at, 'level': value})
    return samples


def roster(at, listed=False, complete=True, ok=True):
    return {'event': 'http', 'who': 'host', 'endpoint': 'get_channel', 'at': at, 'sent': at-.3,
            'ok': ok, 'roster': {'listener_listed': listed, 'usable': complete}}


class EvidenceTests(unittest.TestCase):
    def test_new_pattern_survives_delay(self):
        result = p.decode_pattern(levels(PATTERN), 0, PATTERN)
        self.assertTrue(result['exact'])
        self.assertEqual(result['matched'], 24)

    def test_buffered_wrong_pattern_is_rejected(self):
        old = [1-x for x in PATTERN]
        self.assertFalse(p.decode_pattern(levels(old), 0, PATTERN)['exact'])

    def test_constant_audio_silence_or_missing_samples_cannot_pass(self):
        for samples in ([], [{'at': x['at'], 'level': 35} for x in levels(PATTERN)],
                        [{'at': x['at'], 'level': 0} for x in levels(PATTERN)], levels(PATTERN)[::10]):
            self.assertFalse(p.decode_pattern(samples, 0, PATTERN)['exact'])

    def test_one_wrong_symbol_is_not_an_exact_match(self):
        wrong = PATTERN.copy()
        wrong[8] ^= 1
        self.assertFalse(p.decode_pattern(levels(wrong), 0, PATTERN)['exact'])

    def test_positive_needs_independent_audio_and_complete_absent_lists(self):
        result = {'started': 10, 'finished': 70, 'decode': {'exact': True}, 'rx_delta': 90000}
        events = [roster(9), roster(20), roster(30), roster(60)]
        self.assertTrue(p.classify(result, events)['positive'])
        for bad in (roster(30, listed=True), roster(30, complete=False), roster(30, ok=False)):
            self.assertFalse(p.classify(result, [events[0], events[1], bad, events[3]])['positive'])
        self.assertFalse(p.classify(result, events[1:])['positive'])
        self.assertFalse(p.classify({**result, 'rx_delta': 0}, events)['positive'])
        self.assertFalse(p.classify({**result, 'decode': {'exact': False}}, events)['positive'])
        self.assertFalse(p.classify(result, events + [{'event':'worker_exit','at':40,'expected':False}])['positive'])

    def test_partial_or_unknown_roster_is_not_treated_as_complete(self):
        self.assertFalse(p.roster_info({'users':[{'user_id':1}], 'num_all':2}, 1, 2)['usable'])
        self.assertFalse(p.roster_info({}, 1, 2)['usable'])
        self.assertEqual(p.roster_info({'users':[{'user_id':3}]}, 1, 2)['unexpected'], 1)

    def test_unexpected_participant_in_create_still_registers_cleanup(self):
        class Reply:
            status = 200
            def __enter__(self): return self
            def __exit__(self, *_): return False
            def read(self):
                return json.dumps({'success':True, 'channel':'new-owned-room', 'users':[{'user_id':99}]}).encode()
        with tempfile.TemporaryDirectory() as root:
            args = types.SimpleNamespace(out=str(Path(root)/'run'), clubdeck='/none', max_seconds=10)
            a = {'user_id':1, 'token':'HOST-SECRET', 'device_id':'HOST-DEVICE'}
            b = {'user_id':2, 'token':'LISTENER-SECRET', 'device_id':'LISTENER-DEVICE'}
            probe = p.Probe(args, a, b)
            with patch.object(p.urllib.request, 'urlopen', return_value=Reply()):
                with self.assertRaisesRegex(RuntimeError, 'non-test'):
                    probe.call('host', 'create_channel', {})
            self.assertEqual(probe.channel, 'new-owned-room')
            calls=[]
            probe.call=lambda who, endpoint, body: calls.append((who,endpoint,body)) or {'success':True}
            self.assertTrue(probe.cleanup())
            self.assertEqual(calls[0], ('host','end_channel',{'channel':'new-owned-room','channel_id':None}))
            probe.save()
            text=(Path(root)/'run/events.jsonl').read_text()
            self.assertNotIn('HOST-SECRET', text)
            self.assertNotIn('LISTENER-SECRET', text)


if __name__ == '__main__':
    unittest.main()
