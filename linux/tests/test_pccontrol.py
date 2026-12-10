import http.client
import json
from pathlib import Path
import sys
import tempfile
import threading
import unittest
from unittest.mock import patch
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import pccontrol as pc
import telemetry


class FakeBackend(pc.Backend):
    def __init__(self):
        super().__init__(True)
        self.actions = []
    def execute(self, command, value=None, presets=()):
        self.actions.append((command, value))
    def awake(self, enabled):
        self.actions.append(('awake', enabled))


class ControllerTests(unittest.TestCase):
    def setUp(self):
        self.now = 1000
        self.backend = FakeBackend()
        self.c = pc.Controller({'secret': 'a'*32, 'machine_id': 'test', 'grace_seconds': 300}, self.backend, lambda: self.now)
    def test_grace_does_not_execute_early(self):
        self.assertFalse(self.c.command({'command': 'shutdown'})['executed'])
        self.now += 299
        self.c.tick()
        self.assertEqual(self.backend.actions, [])
        self.now += 1
        self.c.tick()
        self.c.tick()
        self.assertEqual(self.backend.actions, [('shutdown', None)])
    def test_cancel(self):
        self.c.command({'command':'restart', 'minutes':1})
        self.assertTrue(self.c.cancel()['cancelled'])
        self.now += 1000
        self.c.tick()
        self.assertFalse(self.backend.actions)
    def test_replacement(self):
        self.c.command({'command':'shutdown', 'minutes':1})
        self.c.command({'command':'suspend', 'minutes':2})
        self.now += 60
        self.c.tick()
        self.assertFalse(self.backend.actions)
        self.now += 60
        self.c.tick()
        self.assertEqual(self.backend.actions, [('suspend', None)])
    def test_immediate_clears_old_schedule(self):
        self.c.command({'command':'shutdown'})
        self.c.command({'command':'restart','mode':'immediate'})
        self.assertFalse(self.c.schedule()['active'])
        self.assertEqual(self.backend.actions, [('restart', None)])
    def test_invalid_requests_do_not_execute(self):
        for body in [{'command': 'sh -c reboot'}, {'command': 'shutdown','minutes':True},
                     {'command':'shutdown','minutes':-1}, {'command':'shutdown','minutes':4321},
                     {'command':'shutdown','mode':'force'}, {'command':'lock','minutes':1},
                     {'command':[]}, {'command':'forceshutdown'}]:
            with self.subTest(body=body), self.assertRaises(ValueError):
                self.c.command(body)
        self.assertFalse(self.backend.actions)
    def test_awake_expires_and_can_be_indefinite(self):
        self.c.command({'command':'awake','value':1})
        self.now += 60
        self.c.tick()
        self.assertIsNone(self.c.awake_until)
        self.c.command({'command':'awake','value':0})
        self.now += 5000
        self.c.tick()
        self.assertEqual(self.c.awake_until, 0)
        self.c.command({'command':'awakeoff'})
        self.assertIsNone(self.c.awake_until)
    def test_failed_schedule_clears_and_records_failure(self):
        self.c.command({'command':'shutdown','minutes':1})
        self.now += 60
        with patch.object(self.backend, 'execute', side_effect=RuntimeError('failed')):
            self.c.tick()
        self.assertEqual(self.c.last['result'], 'failed')
        self.assertFalse(self.c.schedule()['active'])
    def test_callback_source_validation(self):
        for url in ['http://example.com:80/x', 'http://127.0.0.1:80/x', 'https://192.168.1.3:80/x', 'http://user@192.168.1.3:80/x']:
            with self.assertRaises(ValueError):
                self.c.subscribe({'callback':url}, '192.168.1.3')
        reply = self.c.subscribe({'callback':'http://192.168.1.3:12345/pc/evt'}, '192.168.1.3')
        self.assertIn('id', reply)
    def test_upstream_schedule_fixture(self):
        fixture = Path(__file__).resolve().parents[2] / 'testdata/st-v1/command.schedule.json'
        data = json.loads(fixture.read_text())
        response = self.c.command(data['request'])
        self.assertEqual(response['accepted'], data['response']['body']['accepted'])
        self.assertEqual(response['schedule']['command'], data['request']['command'])
        self.assertEqual(response['schedule']['remaining_seconds'], data['request']['minutes']*60)
    def test_backend_media_protocol_mapping(self):
        backend = pc.Backend(True)
        with patch.object(backend, 'run') as run:
            backend.execute('prev')
            run.assert_called_with(['playerctl','previous'])
            backend.execute('playpause')
            run.assert_called_with(['playerctl','play-pause'])
            backend.execute('volumeup', 7)
            run.assert_called_with(['wpctl','set-volume','--limit','1.0','@DEFAULT_AUDIO_SINK@','7%+'])
            with self.assertRaises(ValueError):
                backend.execute('volume', 101)
    def test_dry_run_never_spawns_processes(self):
        with patch('subprocess.run', side_effect=AssertionError('unexpected run')), patch('subprocess.Popen', side_effect=AssertionError('unexpected spawn')):
            backend = pc.Backend(True)
            for command in pc.POWER:
                backend.execute(command)
            backend.execute('preset', 1, [{'slot':1,'argv':['false']}])
            backend.awake(True)
            backend.awake(False)


class HTTPTests(unittest.TestCase):
    def setUp(self):
        self.backend = FakeBackend()
        self.controller = pc.Controller({'secret':'a'*32,'machine_id':'test'},self.backend)
        self.server = pc.Server(('127.0.0.1',0),self.controller)
        self.worker = threading.Thread(target=self.server.serve_forever)
        self.worker.start()
    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.worker.join()
    def request(self, method, path, body=None, secret='a'*32):
        conn = http.client.HTTPConnection('127.0.0.1',self.server.server_port,timeout=3)
        conn.request(method,path,body,{'X-PC-Secret':secret})
        response = conn.getresponse()
        result = response.status, json.loads(response.read())
        conn.close()
        return result
    def test_auth_and_public_description(self):
        self.assertEqual(self.request('GET','/st/v1/status',secret='wrong')[0],401)
        code, body = self.request('GET','/st/v1/description',secret='')
        self.assertEqual(code,200)
        self.assertNotIn('secret',body)
        self.assertTrue(body['secret_set'])
    def test_status_and_schedule_cancel_over_http(self):
        self.assertEqual(self.request('GET','/st/v1/status')[1]['protocol'],1)
        code, result = self.request('POST','/st/v1/command',json.dumps({'command':'shutdown'}))
        self.assertEqual(code,200)
        self.assertFalse(result['executed'])
        self.assertTrue(self.request('DELETE','/st/v1/schedule')[1]['cancelled'])
        self.assertFalse(self.backend.actions)
    def test_malformed_and_oversize_body(self):
        for body in ['[]','null','{', ' '*8193, '{"command":false}']:
            self.assertEqual(self.request('POST','/st/v1/command',body)[0],400)
        self.assertFalse(self.backend.actions)
    def test_rate_limit(self):
        codes = [self.request('GET','/st/v1/description')[0] for _ in range(11)]
        self.assertEqual(codes[-1],429)
    def test_failed_action_is_not_reported_success(self):
        with patch.object(self.backend,'execute',side_effect=RuntimeError('no permission')):
            self.assertEqual(self.request('POST','/st/v1/command','{"command":"lock"}')[0],502)
    def test_push_delivery(self):
        # Subscribe a second loopback server as the hub; capture and inspect the event.
        events = []
        class Hub(pc.BaseHTTPRequestHandler):
            def log_message(self,*_): pass
            def do_POST(self):
                events.append(json.loads(self.rfile.read(int(self.headers['Content-Length']))))
                self.send_response(200)
                self.end_headers()
        hub = pc.ThreadingHTTPServer(('127.0.0.1',0),Hub)
        worker = threading.Thread(target=hub.serve_forever)
        worker.start()
        try:
            data = json.dumps({'callback':f'http://127.0.0.1:{hub.server_port}/pc/evt'})
            self.assertEqual(self.request('POST','/st/v1/subscribe',data)[0],200)
            self.request('POST','/st/v1/command','{"command":"shutdown"}')
            self.assertEqual(events[0]['type'],'schedule.created')
            self.assertEqual(events[0]['status']['schedule']['command'],'shutdown')
            self.assertNotIn('secret',events[0]['status'])
        finally:
            hub.shutdown()
            hub.server_close()
            worker.join()


class ConfigTests(unittest.TestCase):
    def test_init_is_private_and_never_overwrites(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder)/'config.json'
            pc.initialize(path)
            self.assertEqual(path.stat().st_mode & 0o777,0o600)
            self.assertEqual(len(pc.load_config(path)['secret']),64)
            with self.assertRaises(FileExistsError):
                pc.initialize(path)


class TelemetryTests(unittest.TestCase):
    def test_package_counter_delta_and_wraparound(self):
        self.assertEqual(telemetry.cpu_watts((1, 5_000_000, 100_000_000),
                                            (2, 29_000_000, 100_000_000)), 24)
        self.assertEqual(telemetry.cpu_watts((1, 90_000_000, 100_000_000),
                                            (3, 10_000_000, 100_000_000)), 10)
        self.assertIsNone(telemetry.cpu_watts(None, (2, 29_000_000, 100_000_000)))

    def test_trends_are_enabled_by_default_and_can_be_disabled(self):
        config = {}
        controller = pc.Controller(config, pc.Backend(dry_run=True))
        controller.trends = {'cpuPower': '・・・・・・・・・・・█ │ ²⁴'}
        self.assertEqual(controller.status()['trends'], controller.trends)
        config['telemetry_enabled'] = False
        self.assertNotIn('trends', controller.status())

    def test_mode_only_runs_a_locally_configured_preset(self):
        slots = [{'slot': 2, 'argv': ['/local/desktop-script']},
                 {'slot': 3, 'argv': ['/local/ai-script']}]
        config = {'presets': slots, 'mode_presets': {'ai': 3, 'desktop': 2}}
        backend = pc.Backend(dry_run=True)
        controller = pc.Controller(config, backend)
        with patch.object(backend, 'execute') as execute:
            self.assertTrue(controller.command({'command': 'mode', 'value': 'ai'})['accepted'])
            execute.assert_called_once_with('preset', 3, slots)
            execute.reset_mock()
            self.assertTrue(controller.command({'command': 'mode', 'value': 'desktop'})['accepted'])
            execute.assert_called_once_with('preset', 2, slots)
            execute.reset_mock()
            for request in ({'value': '/bin/sh'}, {'value': 'ai', 'minutes': 1}):
                with self.assertRaises(ValueError):
                    controller.command({'command': 'mode', **request})
            config['mode_presets'] = {}
            with self.assertRaisesRegex(ValueError, 'mode_not_configured'):
                controller.command({'command': 'mode', 'value': 'ai'})
            execute.assert_not_called()


if __name__ == '__main__':
    unittest.main()
