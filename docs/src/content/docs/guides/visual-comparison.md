---
title: Visual comparison
description: Capture two pages or supply two images and compare them pixel by pixel with anti-aliasing tolerance, a difference percentage, a bounding box and a diff image.
sidebar:
  order: 17
keywords: [visual regression, image diff, pixelmatch, screenshot comparison, compare]
---

`POST /api/v1/compare` renders two pages (or takes two base64 images), aligns them and counts differing pixels using a perceptual colour distance in the YIQ space — the same approach as pixelmatch.

```sh
curl -s -X POST localhost:9876/api/v1/compare -H 'Content-Type: application/json' -d '{
  "before": { "url": "https://example.com", "fullPage": true, "disableAnimations": true, "waitForFonts": true },
  "after":  { "url": "https://staging.example.com", "fullPage": true, "disableAnimations": true, "waitForFonts": true },
  "threshold": 0.1,
  "ignoreAntialiasing": true,
  "includeDiffImage": true,
  "diffColor": { "r": 255, "g": 0, "b": 128, "a": 1 }
}' | jq 'del(.diffImage)'
```

```json
{
  "width": 1280,
  "height": 3410,
  "totalPixels": 4364800,
  "diffPixels": 18342,
  "diffPercent": 0.42,
  "match": false,
  "sizeMismatch": false,
  "boundingBox": { "x": 120, "y": 2210, "width": 860, "height": 142 },
  "antialiasedSkipped": 1187,
  "before": { "url": "https://example.com/", "status": 200 },
  "after": { "url": "https://staging.example.com/", "status": 200 },
  "durationMs": 2980
}
```

## Options

| Field | Meaning |
| --- | --- |
| `before`, `after` | Full screenshot requests (any navigation, emulation and screenshot option). |
| `beforeImage`, `afterImage` | Base64 PNG/JPEG/WebP used instead of capturing — compare against a stored baseline. |
| `threshold` | Colour distance 0–1 above which a pixel counts as different (default 0.1). Lower is stricter. |
| `ignoreAntialiasing` | Skip pixels that look like anti-aliasing artefacts; `antialiasedSkipped` reports how many. |
| `includeDiffImage` | Return `diffImage`, a PNG where differing pixels are painted in `diffColor` over a faded greyscale copy of the first image. |
| `includeImages` | Return both captured images as base64. |
| `timeout` | Budget for both captures and the comparison. |

`match` is true when `diffPixels` is zero and the sizes are equal. Images of different sizes are compared over the overlapping area and flagged with `sizeMismatch: true`. `limits.maxImageDiffPixels` (50 M) caps the compared area.

## Making captures stable

Visual tests fail for boring reasons — carets, animations, dates, randomised content, fonts. The screenshot options and emulation fields give you the knobs:

```json
{
  "url": "https://app.example.com/dashboard",
  "viewport": { "width": 1280, "height": 800, "deviceScaleFactor": 1 },
  "locale": "en-US",
  "timezone": "UTC",
  "colorScheme": "light",
  "reducedMotion": "reduce",
  "disableAnimations": true,
  "waitForFonts": true,
  "hideSelectors": [".live-clock", ".avatar"],
  "injectScripts": ["Date.now = () => 1700000000000; Math.random = () => 0.5;"],
  "interceptRules": [{ "urlPattern": "*/api/metrics*", "action": "fulfill", "status": 200, "contentType": "application/json", "body": "{\"visitors\":1234}" }],
  "waitUntil": "networkidle",
  "fullPage": true
}
```

## Workflow

1. Capture a baseline with `/screenshot` (`encoding: "json"`) and store `data`.
2. On each run, call `/compare` with `beforeImage: <baseline>` and `after: { url: … }`.
3. Fail the check when `diffPercent` exceeds your tolerance; attach `diffImage` to the report.
4. Approve by replacing the baseline with `afterImage` (`includeImages: true`).

Comparisons of two live pages (`before`/`after` both URLs) are useful for staging-vs-production checks where no baseline exists.
