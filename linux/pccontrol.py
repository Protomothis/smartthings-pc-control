#!/usr/bin/env python3
"""Linux companion for the upstream SmartThings PC Control Edge driver.
Python 3.10+, standard library only. No remotely supplied shell commands.
"""
import argparse
import datetime as dt
import hashlib
import hmac
import ipaddress
import json
import logging
import os
import re
from pathlib import Path
import secrets
import shutil
import signal
import socket
import subprocess
import threading
import time
import urllib.request
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

VERSION = '1.2.0-linux.2'
ST = 'urn:smartthings-pc-control:device:pc:1'
POWER = {'shutdown': 'poweroff', 'restart': 'reboot', 'suspend': 'suspend', 'hibernate': 'hibernate'}
CONFIG = Path(os.environ.get('XDG_CONFIG_HOME', Path.home() / '.config')) / 'smartthings-pc-control/config.json'
LOG = logging.getLogger('pccontrol')


def stamp(t=None):
    return dt.datetime.fromtimestamp(time.time() if t is None else t, dt.timezone.utc).isoformat(timespec='seconds')


def integer(value, low, high):
    if type(value) is not int or not low <= value <= high:
        raise ValueError(f'integer required: {low}..{high}')
    return value


def load_config(path):
    cfg = json.loads(path.read_text())
    if not isinstance(cfg, dict) or not isinstance(cfg.get('secret'), str) or len(cfg['secret']) < 16:
        raise ValueError('secret must contain at least 16 characters')
    integer(cfg.get('port', 5001), 1024, 65535)
    integer(cfg.get('grace_seconds', 300), 0, 86400)
    for host in cfg.get('allowed_hubs', []):
        ipaddress.ip_address(host)
    for preset in cfg.get('presets', []):
        integer(preset['slot'], 1, 10)
        if not isinstance(preset.get('argv'), list) or not preset['argv'] or not all(isinstance(x, str) for x in preset['argv']):
            raise ValueError('preset argv must be a nonempty string array')
    mode_presets = cfg.get('mode_presets', {})
    if not isinstance(mode_presets, dict) or mode_presets.keys() - {'ai', 'desktop'}:
        raise ValueError('mode_presets accepts ai and desktop')
    slots = {preset['slot'] for preset in cfg.get('presets', [])}
    for slot in mode_presets.values():
        if integer(slot, 1, 10) not in slots:
            raise ValueError('mode_presets must refer to an existing preset')
    return cfg


def initialize(path):
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    cfg = dict(secret=secrets.token_hex(32), machine_id=secrets.token_hex(16),
               listen='0.0.0.0', port=5001, grace_seconds=300, allowed_hubs=[],
               ssdp_interface='0.0.0.0', wol_interface='', presets=[], telemetry_enabled=True, mode_presets={},
               telegram={'bot_token': '', 'allowed_chat_ids': []})
    with open(path, 'x', opener=lambda p, flags: os.open(p, flags, 0o600)) as f:
        json.dump(cfg, f, indent=2)
        f.write('\n')


class Backend:
    def __init__(self, dry_run=False):
        self.dry_run = dry_run
        self.inhibitor = None

    def run(self, argv):
        if self.dry_run:
            LOG.info('DRY RUN: %s', argv[0])
            return ''
        try:
            return subprocess.run(argv, check=True, capture_output=True, text=True, timeout=10).stdout
        except (OSError, subprocess.SubprocessError) as exc:
            raise RuntimeError(f'{argv[0]} failed; check permissions/session and journal') from exc

    def execute(self, command, value=None, presets=()):
        if command in POWER:
            self.run(['systemctl', '--no-ask-password', POWER[command]])
        elif command == 'lock':
            self.run(['loginctl', 'lock-sessions'])
        elif command in ('turnscreenoff', 'turnscreenon'):
            state = 'off' if command.endswith('off') else 'on'
            if os.environ.get('XDG_SESSION_TYPE') == 'wayland':
                if not shutil.which('kscreen-doctor'):
                    raise ValueError('screen control requires KDE Plasma on Wayland')
                self.run(['kscreen-doctor', '--dpms', state])
            else:
                self.run(['xset', 'dpms', 'force', state])
        elif command in ('volume', 'volumeup', 'volumedown'):
            level = f'{integer(value, 0, 100)}%' if command == 'volume' else f'{integer(5 if value is None else value, 1, 100)}%{"+" if command == "volumeup" else "-"}'
            self.run(['wpctl', 'set-volume', '--limit', '1.0', '@DEFAULT_AUDIO_SINK@', level])
        elif command in ('mute', 'unmute'):
            self.run(['wpctl', 'set-mute', '@DEFAULT_AUDIO_SINK@', '1' if command == 'mute' else '0'])
        elif command in ('play', 'pause', 'stop', 'next', 'prev', 'playpause'):
            self.run(['playerctl', {'prev': 'previous', 'playpause': 'play-pause'}.get(command, command)])
        elif command == 'preset':
            slot = integer(value, 1, 10)
            preset = next((p for p in presets if p['slot'] == slot), None)
            if not preset:
                raise ValueError('no_such_preset')
            if preset.get('wait'):
                self.run(preset['argv'])
                return
            if not self.dry_run:
                # Deliberately no shell; argv is configured locally, never from HTTP.
                subprocess.Popen(preset['argv'], stdin=subprocess.DEVNULL,
                                 stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                 start_new_session=True)
        elif command != 'ping':
            raise ValueError('unsupported command')

    def awake(self, enabled):
        if self.inhibitor:
            self.inhibitor.terminate()
            self.inhibitor.wait(timeout=3)
            self.inhibitor = None
        if enabled and not self.dry_run:
            # Block idle actions, not explicit user suspend/shutdown commands.
            self.inhibitor = subprocess.Popen(['systemd-inhibit', '--what=idle', '--mode=block',
                '--who=SmartThings PC Control', '--why=Remote keep-awake', 'sleep', 'infinity'],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            time.sleep(0.1)
            if self.inhibitor.poll() is not None:
                self.inhibitor = None
                raise RuntimeError('idle inhibitor could not be acquired')



class Controller:
    def __init__(self, cfg, backend=None, clock=time.time):
        self.cfg, self.backend, self.clock = cfg, backend or Backend(), clock
        self.lock = threading.RLock()
        self.pending = None
        self.trends = {}
        self.mode_result = 'none'
        self.last = None
        self.awake_until = None
        self.subscriptions = {}
        self.machine_id = cfg.get('machine_id') or hashlib.sha256(Path('/etc/machine-id').read_bytes()).hexdigest()[:32]
        self.stop = threading.Event()

    def description(self):
        return dict(protocol=1, machine_id=self.machine_id, hostname=socket.gethostname(),
                    service_version=VERSION, port=self.cfg.get('port', 5001), secret_set=True)

    def schedule(self):
        if not self.pending:
            return {'active': False}
        name, deadline, origin = self.pending
        return dict(active=True, command=name, execute_at=stamp(deadline), origin=origin,
                    remaining_seconds=max(0, int(deadline-self.clock())))

    def status(self):
        with self.lock:
            result = self.description()
            result.update(platform='linux', mode_result=self.mode_result)
            features = ['awake']
            for tool, feature in [('wpctl', 'audio'), ('playerctl', 'media'), ('notify-send', 'notify')]:
                if shutil.which(tool):
                    features.append(feature)
            if self.cfg.get('presets'):
                features.append('presets')
            battery = {'present': False}
            for folder in Path('/sys/class/power_supply').glob('*'):
                try:
                    if (folder/'type').read_text().strip() == 'Battery':
                        state = (folder/'status').read_text().strip()
                        battery = dict(present=True, percent=int((folder/'capacity').read_text()),
                                       charging=state == 'Charging', ac=state in ('Charging', 'Full'))
                        features.append('battery')
                        break
                except (OSError, ValueError):
                    pass
            selected = None
            interface = self.cfg.get('wol_interface', '')
            if interface and interface in os.listdir('/sys/class/net'):
                mac = (Path('/sys/class/net') / interface / 'address').read_text().strip()
                enabled = capable = False
                if shutil.which('ethtool') and not self.backend.dry_run:
                    try:
                        info = self.backend.run(['ethtool', interface])
                        supported = re.search(r'Supports Wake-on:\s*(\S+)', info)
                        current = re.search(r'(?m)^\s*Wake-on:\s*(\S+)', info)
                        capable = bool(supported and 'g' in supported[1])
                        enabled = bool(current and 'g' in current[1])
                    except RuntimeError:
                        pass
                source = 'ethtool'
                if not capable and self.cfg.get('wol_connection') and not self.backend.dry_run:
                    try:
                        configured = self.backend.run(['nmcli', '-g', '802-3-ethernet.wake-on-lan', 'connection', 'show', self.cfg['wol_connection']]).strip()
                        if configured in ('magic', '64', '64 (magic)'):
                            enabled = capable = True
                            source = 'NetworkManager configuration (not live hardware query)'
                    except RuntimeError:
                        pass
                selected = dict(name=interface, mac=mac, ip='', wol_enabled=enabled, wol_capable=capable, source=source)
            audio = {'available': False}
            if 'audio' in features and not self.backend.dry_run:
                try:
                    reading = self.backend.run(['wpctl', 'get-volume', '@DEFAULT_AUDIO_SINK@'])
                    audio = dict(available=True, volume=round(float(reading.split()[1])*100), muted='MUTED' in reading)
                except (RuntimeError, ValueError, IndexError):
                    pass
            result.update(power='on', uptime_seconds=int(float(Path('/proc/uptime').read_text().split()[0])),
                grace=dict(enabled=self.cfg.get('grace_seconds', 300)>0, seconds=self.cfg.get('grace_seconds', 300)),
                schedule=self.schedule(), last_command=self.last, update={'available': False, 'latest': ''},
                wol=dict(ready=bool(selected and selected['wol_enabled']), selected=selected, adapters=[]), display='unknown', session={'exposed': False},
                features=features, battery=battery, audio=audio, media={'status': 'unknown'},
                awake=dict(on=self.awake_until is not None, until=stamp(self.awake_until) if self.awake_until else ''),
                presets=[dict(slot=p['slot'], name=p.get('name', str(p['slot']))) for p in self.cfg.get('presets', [])])
            if self.cfg.get('telemetry_enabled', True):
                result['trends'] = self.trends
            return result

    def command(self, body, origin='smartthings'):
        with self.lock:
            name = body.get('command')
            if not isinstance(name, str):
                raise ValueError('command must be a string')
            name = name.lower().strip()
            mode = body.get('mode', 'default')
            if mode not in ('', 'default', 'immediate', 'grace'):
                raise ValueError('unknown mode')
            minutes = integer(body.get('minutes', 0), 0, 4320)
            value = body.get('value')
            if name == 'mode':
                if minutes or value not in ('ai', 'desktop'):
                    raise ValueError('invalid mode target')
                slot = self.cfg.get('mode_presets', {}).get(value)
                self.mode_result = 'failed'
                if slot is None:
                    raise ValueError('mode_not_configured')
                self.backend.execute('preset', slot, self.cfg.get('presets', []))
                self.mode_result = value + 'Sent'
                self.last = dict(command=name, origin=origin, at=stamp(self.clock()))
                self.publish('remote.executed')
                return dict(accepted=True, executed=True, schedule=self.schedule())
            if name in ('awake', 'awakeoff'):
                if minutes:
                    raise ValueError('use value for awake minutes')
                period = integer(60 if value is None else value, 0, 1440)
                self.backend.awake(name == 'awake')
                self.awake_until = (self.clock()+period*60 if period else 0) if name == 'awake' else None
            else:
                known = set(POWER) | {'lock','turnscreenoff','turnscreenon','ping','volume','volumeup','volumedown','mute','unmute','play','pause','stop','next','prev','playpause','preset'}
                if name not in known:
                    raise ValueError('unsupported command')
                if minutes and name not in POWER:
                    raise ValueError('only power commands can be scheduled')
                delay = minutes*60
                if not delay and name in POWER and mode != 'immediate':
                    delay = self.cfg.get('grace_seconds', 300)
                if delay:
                    self.pending = (name, self.clock()+delay, 'remote' if not minutes else origin)
                else:
                    if name in POWER:
                        self.publish('power.stopping', {'reason': name})
                    self.backend.execute(name, value, self.cfg.get('presets', []))
                    if name in POWER:
                        self.pending = None
                self.last = dict(command=name, origin=origin, at=stamp(self.clock()))
                self.publish('schedule.created' if delay else 'remote.executed')
                response = dict(accepted=True, executed=not bool(delay), schedule=self.schedule())
                if name in ('volume', 'volumeup', 'volumedown', 'mute', 'unmute'):
                    response['audio'] = self.status()['audio']
                if name == 'preset':
                    preset = next(p for p in self.cfg['presets'] if p['slot'] == value)
                    response['preset'] = dict(slot=value, name=preset.get('name', str(value)), started=True)
                return response
            self.publish('awake.changed')
            return dict(accepted=True, executed=True, schedule=self.schedule(), awake=self.status()['awake'])

    def cancel(self):
        with self.lock:
            existed = self.pending is not None
            self.pending = None
            self.publish('schedule.cancelled')
            return {'cancelled': existed}

    def tick(self):
        with self.lock:
            if self.awake_until and self.clock() >= self.awake_until:
                self.backend.awake(False)
                self.awake_until = None
                self.publish('awake.changed')
            if self.pending and self.clock() >= self.pending[1]:
                name = self.pending[0]
                self.pending = None
                try:
                    self.publish('power.stopping', {'reason': name})
                    self.backend.execute(name)
                    self.last = dict(command=name, origin='schedule', at=stamp(self.clock()), result='executed')
                except RuntimeError:
                    self.last = dict(command=name, origin='schedule', at=stamp(self.clock()), result='failed')
                    LOG.error('Scheduled action failed; check permissions/session')

    def subscribe(self, body, peer):
        url = body.get('callback', '')
        parsed = urllib.parse.urlsplit(url)
        # Literal source-IP matching prevents SSRF, DNS rebinding and redirects.
        if parsed.scheme != 'http' or parsed.hostname != peer or parsed.username or parsed.password or parsed.fragment or not parsed.port:
            raise ValueError('callback must be an HTTP URL on the requesting IP with explicit port')
        ttl = integer(body.get('ttl_seconds', 600), 60, 3600)
        with self.lock:
            ident = hashlib.sha256(peer.encode()).hexdigest()[:16]
            self.subscriptions = {k: v for k, v in self.subscriptions.items() if v[1] > self.clock()}
            if ident not in self.subscriptions and len(self.subscriptions) >= 4:
                raise ValueError('too many subscriptions')
            self.subscriptions[ident] = (url, self.clock()+ttl)
        return dict(id=ident, expires_at=stamp(self.clock()+ttl))

    def publish(self, kind, data=None):
        # Bounded (one per source) subscriptions; no secret is sent to callbacks.
        payload = dict(protocol=1, machine_id=self.machine_id, type=kind, at=stamp(), data=data or {}, status=self.status())
        for ident, (url, expiry) in list(self.subscriptions.items()):
            if expiry <= self.clock():
                self.subscriptions.pop(ident, None)
                continue
            try:
                req = urllib.request.Request(url, json.dumps(payload).encode(), {'Content-Type': 'application/json'})
                with NO_REDIRECT.open(req, timeout=1) as response:
                    response.read(1024)
            except Exception:
                LOG.warning('Hub push delivery failed')


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


NO_REDIRECT = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())


class Handler(BaseHTTPRequestHandler):
    def setup(self):
        super().setup()
        self.connection.settimeout(5)

    def log_message(self, *_):
        pass  # Never log request URLs or authentication headers.

    def reply(self, code, data):
        payload = json.dumps(data).encode()
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(payload)))
        self.send_header('Cache-Control', 'no-store')
        self.end_headers()
        self.wfile.write(payload)

    def dispatch(self):
        controller = self.server.controller
        peer = self.client_address[0]
        try:
            with self.server.rate_lock:
                now = time.monotonic()
                self.server.rates = {ip: v for ip, v in self.server.rates.items() if now-v[0]<1}
                start, count = self.server.rates.get(peer, (now, 0))
                self.server.rates[peer] = (start, count+1)
            if count >= 10:
                return self.reply(429, {'error': 'rate limited'})
            if self.path == '/st/v1/description' and self.command == 'GET':
                return self.reply(200, controller.description())
            hubs = controller.cfg.get('allowed_hubs', [])
            if hubs and peer not in hubs and peer != '127.0.0.1':
                return self.reply(403, {'error': 'hub not allowed'})
            if not hmac.compare_digest(self.headers.get('X-PC-Secret', '').encode(), controller.cfg['secret'].encode()):
                return self.reply(401, {'error': 'unauthorized'})
            body = {}
            if self.command == 'POST':
                if self.headers.get('Transfer-Encoding'):
                    raise ValueError('chunked requests unsupported')
                length = int(self.headers.get('Content-Length', '0'))
                integer(length, 1, 8192)
                body = json.loads(self.rfile.read(length))
                if not isinstance(body, dict):
                    raise ValueError('JSON object required')
            route = (self.command, self.path)
            if route == ('GET', '/st/v1/status'):
                result = controller.status()
            elif route == ('POST', '/st/v1/command'):
                result = controller.command(body)
            elif route == ('DELETE', '/st/v1/schedule'):
                result = controller.cancel()
            elif route == ('POST', '/st/v1/subscribe'):
                result = controller.subscribe(body, peer)
            elif self.command == 'DELETE' and self.path.startswith('/st/v1/subscribe/'):
                ident = hashlib.sha256(peer.encode()).hexdigest()[:16]
                with controller.lock:
                    if self.path.rsplit('/', 1)[1] != ident:
                        raise ValueError('subscription owner mismatch')
                    controller.subscriptions.pop(ident, None)
                result = {'ok': True}
            elif route == ('POST', '/st/v1/notify'):
                title, text = body.get('title', 'SmartThings'), body.get('text', '')
                if not isinstance(title, str) or not isinstance(text, str) or not 1 <= len(text) <= 200 or len(title)>80:
                    raise ValueError('invalid notification text')
                controller.backend.run(['notify-send', '--', title, text])
                result = {'ok': True}
            else:
                return self.reply(404, {'error': 'not found'})
            self.reply(200, result)
        except (ValueError, TypeError, KeyError):
            self.reply(400, {'error': 'invalid or unsupported request'})
        except (RuntimeError, OSError):
            self.reply(502, {'error': 'action failed; check service journal'})

    do_GET = do_POST = do_DELETE = dispatch


class Server(ThreadingHTTPServer):
    daemon_threads = True
    def __init__(self, addr, controller):
        self.controller = controller
        self.rates = {}
        self.rate_lock = threading.Lock()
        self.slots = threading.BoundedSemaphore(16)
        super().__init__(addr, Handler)

    def process_request(self, request, address):
        if not self.slots.acquire(blocking=False):
            self.shutdown_request(request)
            return
        try:
            super().process_request(request, address)
        except Exception:
            self.slots.release()
            raise

    def process_request_thread(self, request, address):
        try:
            super().process_request_thread(request, address)
        finally:
            self.slots.release()


def ssdp(controller):
    while not controller.stop.is_set():
        try:
            serve_ssdp(controller)
        except OSError as exc:
            LOG.warning('SSDP unavailable (%s); retrying in 5 seconds', exc)
            controller.stop.wait(5)


def serve_ssdp(controller):
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM, socket.IPPROTO_UDP) as sock:
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        sock.bind(('', 1900))
        sock.setsockopt(socket.IPPROTO_IP, socket.IP_ADD_MEMBERSHIP,
            socket.inet_aton('239.255.255.250')+socket.inet_aton(controller.cfg.get('ssdp_interface', '0.0.0.0')))
        sock.settimeout(1)
        last_reply = 0.0
        while not controller.stop.is_set():
            try:
                data, peer = sock.recvfrom(4096)
            except socket.timeout:
                continue
            text = data.decode('ascii', errors='ignore')
            headers = dict(line.lower().split(':', 1) for line in text.split('\r\n')[1:] if ':' in line)
            if not text.startswith('M-SEARCH * HTTP/1.1\r\n') or headers.get('st', '').strip() != ST or headers.get('man', '').strip() != '"ssdp:discover"':
                continue
            if time.monotonic()-last_reply < 0.25:
                continue
            last_reply = time.monotonic()
            with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as route:
                route.connect(peer)
                local_ip = route.getsockname()[0]
            reply = '\r\n'.join(['HTTP/1.1 200 OK', 'CACHE-CONTROL: max-age=120', 'EXT:',
                f'LOCATION: http://{local_ip}:{controller.cfg.get("port", 5001)}/st/v1/description',
                f'ST: {ST}', f'USN: uuid:{controller.machine_id}::{ST}', '', ''])
            sock.sendto(reply.encode(), peer)



def telegram(controller):
    cfg = controller.cfg.get('telegram', {})
    token, allowed = cfg.get('bot_token'), {str(x) for x in cfg.get('allowed_chat_ids', [])}
    if not token or not allowed:
        return
    def call(method, params):
        req = urllib.request.Request(f'https://api.telegram.org/bot{token}/{method}',
                                     json.dumps(params).encode(), {'Content-Type': 'application/json'})
        with urllib.request.urlopen(req, timeout=35) as response:
            result = json.load(response)
            if not result.get('ok'):
                raise RuntimeError('Telegram request failed')
            return result['result']
    offset = 0
    # Discard commands queued while the service was offline.
    while not controller.stop.is_set():
        try:
            initial = call('getUpdates', {'offset': -1, 'timeout': 0})
            if initial:
                offset = initial[-1]['update_id']+1
            break
        except Exception:
            LOG.warning('Telegram initialization failed; retrying')
            controller.stop.wait(5)
    while not controller.stop.is_set():
        try:
            for update in call('getUpdates', {'offset': offset, 'timeout': 25, 'allowed_updates': ['message']}):
                offset = update['update_id']+1
                msg = update.get('message', {})
                chat = str(msg.get('chat', {}).get('id', ''))
                if chat not in allowed or time.time()-msg.get('date', 0)>120:
                    continue
                words = msg.get('text', '').split()
                if not words:
                    continue
                command = words[0].split('@')[0].lstrip('/')
                try:
                    if command == 'status':
                        reply = json.dumps(controller.status(), ensure_ascii=False)
                    elif command == 'cancel':
                        reply = str(controller.cancel())
                    elif command in POWER or command in ('lock', 'ping'):
                        reply = str(controller.command({'command': command, 'minutes': int(words[1]) if len(words)>1 else 0}, 'telegram'))
                    else:
                        reply = '/status /shutdown [분] /restart [분] /suspend [분] /hibernate [분] /lock /cancel'
                except (ValueError, RuntimeError):
                    reply = '명령을 실행하지 못했습니다. 설정과 서비스 로그를 확인해 주세요.'
                call('sendMessage', {'chat_id': chat, 'text': reply[:4000]})
        except Exception:
            LOG.warning('Telegram connection failed; retrying')
            controller.stop.wait(5)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--config', type=Path, default=CONFIG)
    parser.add_argument('--dry-run', action='store_true', help='never execute OS actions')
    parser.add_argument('action', choices=['init', 'run', 'status', 'cancel', 'version'])
    args = parser.parse_args()
    logging.basicConfig(level=logging.INFO, format='%(asctime)s %(levelname)s %(message)s')
    if args.action == 'version':
        print(VERSION)
        return
    if args.action == 'init':
        initialize(args.config)
        print(f'Created private configuration: {args.config}')
        return
    cfg = load_config(args.config)
    if args.action in ('status', 'cancel'):
        route = 'status' if args.action == 'status' else 'schedule'
        req = urllib.request.Request(f'http://127.0.0.1:{cfg.get("port", 5001)}/st/v1/{route}',
            headers={'X-PC-Secret': cfg['secret']}, method='GET' if route == 'status' else 'DELETE')
        with NO_REDIRECT.open(req, timeout=10) as response:
            print(json.dumps(json.load(response), ensure_ascii=False, indent=2))
        return
    controller = Controller(cfg, Backend(args.dry_run))
    server = Server((cfg.get('listen', '0.0.0.0'), cfg.get('port', 5001)), controller)
    for sig in (signal.SIGTERM, signal.SIGINT):
        signal.signal(sig, lambda *_: controller.stop.set())
    if cfg.get('telemetry_enabled', True) and not args.dry_run:
        from telemetry import collect
        threading.Thread(target=collect, args=(controller,), daemon=True).start()
    for target, arguments in [(server.serve_forever, ()), (ssdp, (controller,)), (telegram, (controller,))]:
        threading.Thread(target=target, args=arguments, daemon=True).start()
    LOG.info('Linux PC Control %s listening on port %s (dry-run=%s)', VERSION, server.server_port, args.dry_run)
    try:
        while not controller.stop.wait(0.5):
            controller.tick()
    finally:
        controller.stop.set()
        controller.backend.awake(False)
        server.shutdown()
        server.server_close()


if __name__ == '__main__':
    main()
