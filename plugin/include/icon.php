<?php
/* Otogakure: the plugin's icon, drawn here so it can follow the Phosphor theme: headphones in the
 * theme's icon colour and the sound wave in its accent colour, on a clear background. Without the
 * theme: dark headphones and an amber wave. Redone only when the theme or its accent changes.
 * Copyright (C) 2026 f3bandit. MIT License. */

function otogakure_icon() {
  $plg = '/usr/local/emhttp/plugins/otogakure';
  $out = "$plg/images/otogakure.png";
  $head = 0x3a3a40; $wave = 0xffb347;
  $state = '/usr/local/emhttp/plugins/phosphor.theme/include/state.php';
  if (is_file($state)) {
    require_once $state;
    $ph = phosphor_theme_state();
    if ($ph['active']) { $head = 0xece8e1; $wave = $ph['acc']; }
  }
  $want = sprintf('%06x-%06x', $head, $wave);
  if (is_file($out) && @file_get_contents("$plg/images/.icon") === $want) return;
  if (!function_exists('imagecreatetruecolor')) return;

  $S = 4; $N = 128 * $S;                      // drawn at 4x, then scaled down for smooth edges
  $im = imagecreatetruecolor($N, $N);
  imagealphablending($im, false); imagesavealpha($im, true);
  imagefill($im, 0, 0, imagecolorallocatealpha($im, 0, 0, 0, 127));
  imagealphablending($im, true);
  $col = fn($c) => imagecolorallocate($im, ($c >> 16) & 255, ($c >> 8) & 255, $c & 255);
  $h = $col($head); $w = $col($wave);
  // the SVG's 4..124 viewBox mapped onto 0..128
  $X = fn($x) => ($x - 4) * 128 / 120 * $S;
  $R = fn($r) => $r * 128 / 120 * $S;
  $dot = function ($x, $y, $r, $c) use ($im, $X, $R) { imagefilledellipse($im, (int)$X($x), (int)$X($y), (int)(2 * $R($r)), (int)(2 * $R($r)), $c); };
  $stroke = function ($x1, $y1, $x2, $y2, $width, $c) use ($dot) {
    $n = max(1, (int)(hypot($x2 - $x1, $y2 - $y1) * 4));
    for ($i = 0; $i <= $n; $i++) $dot($x1 + ($x2 - $x1) * $i / $n, $y1 + ($y2 - $y1) * $i / $n, $width / 2, $c);
  };
  // headband: an arc of radius 42 around (64,58), with straight ends down to y=74
  for ($a = 180; $a <= 360; $a += 0.5) $dot(64 + 42 * cos(deg2rad($a)), 58 + 42 * sin(deg2rad($a)), 4.5, $h);
  $stroke(22, 58, 22, 74, 9, $h); $stroke(106, 58, 106, 74, 9, $h);
  // ear cups: 20x44 rounded rectangles
  foreach ([10, 98] as $x) {
    imagefilledrectangle($im, (int)$X($x), (int)$X(64 + 8), (int)$X($x + 20), (int)$X(108 - 8), $h);
    imagefilledrectangle($im, (int)$X($x + 8), (int)$X(64), (int)$X($x + 12), (int)$X(108), $h);
    foreach ([[8, 72], [12, 72], [8, 100], [12, 100]] as [$dx, $y]) $dot($x + $dx, $y, 8, $h);
  }
  // sound wave
  foreach ([[40, 82, 90], [48, 74, 98], [56, 80, 92], [64, 62, 110], [72, 70, 102], [80, 76, 96], [88, 82, 90]] as [$x, $y1, $y2])
    $stroke($x, $y1, $x, $y2, 5, $w);

  $o = imagecreatetruecolor(128, 128);
  imagealphablending($o, false); imagesavealpha($o, true);
  imagecopyresampled($o, $im, 0, 0, 0, 0, 128, 128, $N, $N);
  @mkdir("$plg/images", 0755);
  imagepng($o, $out);
  @file_put_contents("$plg/images/.icon", $want);
  @mkdir("$plg/icons", 0755);
  @copy($out, "$plg/icons/otogakure.png");
}

if (PHP_SAPI === 'cli' && realpath($argv[0] ?? '') === __FILE__) otogakure_icon();
