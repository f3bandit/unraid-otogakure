<?php
/* Otogakure: the Unraid settings page's actions. Settings are written here, not by Otogakure's own
 * web page, so they can always be fixed from Unraid (forgotten password, port in use, wrong folder).
 * Copyright (C) 2026 f3bandit. MIT License. */
header('Content-Type: application/json');
$plg = '/usr/local/emhttp/plugins/otogakure';
$cfgFile = '/boot/config/plugins/otogakure/otogakure.cfg';
$rc = "$plg/scripts/rc.otogakure";

function cfg_read() {
  global $plg, $cfgFile;
  $c = @parse_ini_file("$plg/default.cfg") ?: [];
  if (is_file($cfgFile)) $c = array_merge($c, @parse_ini_file($cfgFile, false, INI_SCANNER_RAW) ?: []);
  return $c;
}
function cfg_write($c) {
  global $cfgFile;
  @mkdir(dirname($cfgFile), 0700, true);
  $out = '';
  foreach ($c as $k => $v) $out .= $k . '="' . str_replace(['"', "\n", "\r"], '', (string)$v) . "\"\n";
  file_put_contents("$cfgFile.tmp", $out);
  chmod("$cfgFile.tmp", 0600);   // holds the speakers' share password
  rename("$cfgFile.tmp", $cfgFile);
}
// the web page's address: Unraid's own HTTPS name when its certificate is there, else plain http
function otoUrl($c, $ip) {
  $pem = @file_get_contents('/boot/config/ssl/certs/certificate_bundle.pem');
  if ($pem && ($x = @openssl_x509_parse($pem)) && preg_match('/^\*\.(.+)$/', $x['subject']['CN'] ?? '', $m))
    return 'https://' . str_replace('.', '-', $ip) . '.' . $m[1] . ':' . $c['PORT'] . '/';
  return "http://$ip:{$c['PORT']}/";
}
function running() { global $rc; exec("$rc status", $o, $code); return $code === 0; }
// Otogakure's own API on its local plain-http port (only answers this machine)
function oto_api($c, $path, $body = null) {
  $hdr = "Content-Type: application/json\r\n" . ($c['API_TOKEN'] ? "Authorization: Bearer {$c['API_TOKEN']}\r\n" : '');
  $opt = ['timeout' => 8, 'ignore_errors' => true, 'header' => $hdr];
  if ($body !== null) { $opt['method'] = 'POST'; $opt['content'] = json_encode($body); }
  $r = @file_get_contents("http://127.0.0.1:" . ((int)$c['PORT'] + 1) . $path, false, stream_context_create(['http' => $opt]));
  return $r === false ? null : json_decode($r, true);
}
function profiles_file($c) { return rtrim($c['DATA_DIR'] ?: '/mnt/user/appdata/otogakure', '/') . '/profiles.json'; }
function sh($cmd) { exec("$cmd 2>&1", $o); return implode("\n", $o); }
function ok($extra = []) { echo json_encode(['ok' => true] + $extra); exit; }
function bad($msg) { echo json_encode(['ok' => false, 'error' => $msg]); exit; }

$c = cfg_read();
switch ($_POST['do'] ?? '') {
  case 'status':
    $ip = trim(sh("ip -4 route get 1.1.1.1 | awk '{for(i=1;i<NF;i++) if(\$i==\"src\") print \$(i+1)}'"));
    $st = null;
    if (running()) {
      $ctx = stream_context_create(['http' => ['timeout' => 4, 'header' => $c['API_TOKEN'] ? "Authorization: Bearer {$c['API_TOKEN']}\r\n" : '']]);
      $st = json_decode((string)@file_get_contents("http://127.0.0.1:" . ((int)$c['PORT'] + 1) . "/api/status", false, $ctx), true);
    }
    ok(['running' => running(), 'url' => otoUrl($c, $ip), 'status' => $st,
        'log' => sh('tail -n 25 /var/log/otogakure.log'), 'hasPass' => $c['WEB_PASS_HASH'] !== '', 'hasSmbPass' => $c['SMB_PASS'] !== '',
        'token' => $c['API_TOKEN']]);
  case 'save':
    $port = (int)($_POST['PORT'] ?? 0);
    if ($port < 1024 || $port > 65535) bad('The port must be between 1024 and 65535.');
    $music = rtrim(trim($_POST['MUSIC_PATH'] ?? ''), '/');
    if (!preg_match('#^/mnt/user/[^/]+#', $music) || !is_dir($music)) bad('The music folder must be an existing folder in a share, like /mnt/user/Music.');
    $host = trim($_POST['SHARE_HOST'] ?? '');
    if ($host !== '' && !filter_var($host, FILTER_VALIDATE_IP) && !preg_match('/^[A-Za-z0-9.-]+$/', $host)) bad('The NAS address must be an IP address or host name.');
    $c['PORT'] = $port; $c['MUSIC_PATH'] = $music; $c['SHARE_HOST'] = $host;
    $c['SMB_USER'] = trim($_POST['SMB_USER'] ?? '');
    if (($_POST['SMB_PASS'] ?? '') !== '') $c['SMB_PASS'] = $_POST['SMB_PASS'];   // blank keeps the saved one
    $c['SERVICE'] = ($_POST['SERVICE'] ?? 'enable') === 'disable' ? 'disable' : 'enable';
    cfg_write($c);
    if ($c['SERVICE'] === 'enable') sh("$rc restart"); else sh("$rc stop");
    ok();
  case 'webpass':
    $p = $_POST['password'] ?? '';
    if ($p !== '' && strlen($p) < 6) bad('Use at least 6 characters, or leave it empty to turn the password off.');
    $c['WEB_PASS_HASH'] = $p === '' ? '' : hash('sha256', 'otogakure:' . $p);   // same as hashPass in config.go
    cfg_write($c); sh("$rc reload");
    ok();
  case 'token':
    $c['API_TOKEN'] = ($_POST['clear'] ?? '') ? '' : bin2hex(random_bytes(24));
    cfg_write($c); sh("$rc reload");
    ok(['token' => $c['API_TOKEN']]);
  case 'profiles':
    $list = running() ? oto_api($c, '/api/profiles') : null;
    if (!is_array($list)) $list = json_decode((string)@file_get_contents(profiles_file($c)), true) ?: [];
    ok(['profiles' => $list]);
  case 'profiles_save':
    $in = json_decode($_POST['profiles'] ?? '[]', true);
    if (!is_array($in)) bad('Bad profile list.');
    $list = []; $seen = [];
    foreach ($in as $p) {
      $name = trim((string)($p['name'] ?? '')); $folder = rtrim(trim((string)($p['folder'] ?? '')), '/');
      if ($name === '') bad('Every profile needs a name.');
      if (isset($seen[strtolower($name)])) bad("There are two profiles called $name.");
      if (!preg_match('#^/mnt/user/[^/]+#', $folder) || !is_dir($folder)) bad("Pick an existing folder inside a share for $name (under /mnt/user).");
      $seen[strtolower($name)] = 1; $list[] = ['name' => $name, 'folder' => $folder];
    }
    if (running()) {
      $r = oto_api($c, '/api/profiles', $list);
      if (!is_array($r) || isset($r['error'])) bad($r['error'] ?? 'Otogakure did not answer.');
      ok(['profiles' => $r]);
    }
    $f = profiles_file($c); @mkdir(dirname($f), 0755, true);
    file_put_contents("$f.tmp", json_encode($list, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)); rename("$f.tmp", $f);
    ok(['profiles' => $list]);
  case 'start': case 'stop': case 'restart':
    ok(['out' => sh("$rc {$_POST['do']}")]);
  case 'rescan':
    if (!running()) bad('Otogakure is not running.');
    $ctx = stream_context_create(['http' => ['method' => 'POST', 'timeout' => 5,
      'header' => "Content-Type: application/json\r\n" . ($c['API_TOKEN'] ? "Authorization: Bearer {$c['API_TOKEN']}\r\n" : ''), 'content' => '{}']]);
    if (@file_get_contents("http://127.0.0.1:" . ((int)$c['PORT'] + 1) . "/api/rescan", false, $ctx) === false) bad('Otogakure did not answer.');
    ok();
}
bad('unknown action');
