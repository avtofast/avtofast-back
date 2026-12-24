# Avtofast Admin API

The contract between `avtofast-back` and the admin panel (`avtofast-admin`, a
React SPA served from `https://admin.avtofast.uz`). All paths are under
`/v1`. JSON in and out; dates are RFC 3339 strings; money is whole so'm
(integer, no decimals).

Errors use the API's usual envelope:

```json
{ "error": { "code": "SOME_CODE", "message": "Human readable", "details": null } }
```

## Authentication — one-time code through the Telegram bot

There are no admin passwords. An admin is an Avtofast account whose role is
`admin` (granted with `go run ./cmd/admin -grant -phone +998901234567` or
`-telegram 123456789`). The admin must have pressed /start in @avtofast_bot
once, so the bot can write to them.

### `POST /v1/admin/auth/request`
```json
{ "login": "+998901234567" }
```
`login` is a phone number (`+998…`, spaces allowed), a numeric Telegram id,
or a Telegram `@username`. If it names an admin the bot can reach, a 6-digit
code is sent to them in Telegram (valid 5 minutes, 5 attempts).

Response is always `200 { "sent": true }` — it never reveals whether the
login exists. Rate limited (5 per 10 minutes per login and per IP).

### `POST /v1/admin/auth/verify`
```json
{ "login": "+998901234567", "code": "482913" }
```
`200`:
```json
{ "token": "eyJ…", "expiresAt": "2026-12-21T03:00:00Z",
  "admin": { "id": "usr_…", "displayName": "Murtazo", "role": "admin" } }
```
`401 INVALID_CODE` for a wrong/expired code. The token is a Bearer token for
every other admin call; it lives 12 hours. On `401` from any call the panel
returns to the login screen.

### `GET /v1/admin/me`
`200 { "id": "usr_…", "displayName": "Murtazo", "role": "admin" }`

## Dashboard

### `GET /v1/admin/stats`
```json
{
  "users":       { "total": 1240, "today": 18, "last7d": 143 },
  "active":      { "today": 312, "last7d": 806 },
  "answersToday": 9120,
  "diagnostics": { "total": 940, "avgPassProbability": 0.21 },
  "mockExams":   { "total": 512, "passed": 133 },
  "subscriptions": { "active": 87 },
  "revenue":     { "last30d": 10353000, "total": 21004000 },
  "series": [
    { "day": "2026-12-07", "signups": 12, "active": 280, "answers": 8400 }
  ]
}
```
`series` covers the last 14 days (Tashkent dates), oldest first.

## Students

### `GET /v1/admin/users?q=&page=1&limit=50`
`q` matches name, phone or Telegram id. Newest first.
```json
{
  "items": [
    {
      "id": "usr_…",
      "displayName": "Ali Valiyev",
      "phone": "+998901234567",
      "telegramId": 123456789,
      "provider": "telegram",
      "role": "user",
      "createdAt": "…",
      "lastActiveAt": "…",
      "answered": 640,
      "accuracy": 0.82,
      "passProbability": 0.64,
      "subscription": { "tier": "premium", "expiresAt": "…" }
    }
  ],
  "total": 1240, "page": 1, "limit": 50
}
```
`lastActiveAt`, `passProbability`, `subscription.expiresAt`, `phone` and
`telegramId` may be `null`. `accuracy` is 0..1.

### `GET /v1/admin/users/:id`
```json
{
  "user": { …same fields as a list item… },
  "onboarding": { "targetExamDate": "2027-01-15", "dailyQuestionGoal": 20 },
  "stats": { "xp": 7400, "streakDays": 6, "answered": 640, "correct": 525,
             "completedMockExams": 4, "passedMockExams": 2 },
  "learning": {
    "passProbability": 0.64,
    "groups": [ { "key": "signs", "title": "Yoʻl belgilari", "answered": 60,
                  "correct": 52, "mastery": 0.85, "weight": 0.22, "level": "strong" } ],
    "diagnostic": { "correct": 9, "total": 16, "passProbability": 0.05,
                    "level": "intermediate", "completedAt": "…" }
  },
  "recentSessions": [
    { "id": "ps_…", "mode": "lesson", "createdAt": "…", "total": 20, "answered": 20, "correct": 17 }
  ],
  "mockExams": [
    { "id": "exam_…", "startedAt": "…", "correct": 18, "total": 20, "passed": true }
  ]
}
```
`onboarding`, `learning.passProbability` and `learning.diagnostic` may be
`null`. `level` is `unknown | weak | fair | strong`. `mode` is one of
`lesson, diagnostic, category, ticket, sign, mistake_review, adaptive`.

### `POST /v1/admin/users/:id/subscription`
Grant or extend premium by hand (cash payment, support). Either a plan or a
number of days:
```json
{ "planId": 2 }        // or
{ "days": 7, "note": "Naqd to'lov" }
```
`200 { "tier": "premium", "expiresAt": "…" }`. Extends from the current
expiry if it is still in the future.

## Results

### `GET /v1/admin/results?type=mock|diagnostic&page=1&limit=50`
Newest first.
```json
{
  "items": [
    { "id": "exam_…", "type": "mock", "at": "…",
      "user": { "id": "usr_…", "displayName": "Ali Valiyev" },
      "correct": 17, "total": 20, "passed": false, "passProbability": null }
  ],
  "total": 512, "page": 1, "limit": 50
}
```
For `diagnostic` items `passed` is `null` and `passProbability` is set.

## Questions

### `GET /v1/admin/topics`
```json
{ "groups": [ { "key": "signs", "title": "Yoʻl belgilari",
    "topics": [ { "key": "signs_warning", "title": "Ogohlantiruvchi belgilar",
                  "source": "YHQ 1-ilova, 1-boʻlim", "questionCount": 36 } ] } ] }
```

### `GET /v1/admin/questions?q=&category=&sort=recent|hardest&page=1&limit=30`
```json
{
  "items": [
    {
      "id": "pd_2132",
      "category": "signs_warning",
      "prompt": "Ushbu yo'l belgisi nima haqida ogohlantiradi?",
      "imageUrl": "/medias/questions/x.webp",
      "choices": [ { "id": "a", "text": "…" }, { "id": "b", "text": "…" } ],
      "correctChoiceId": "b",
      "explanation": "…",
      "reference": "YHQ 1-ilova",
      "status": "published",
      "attempts": 1830,
      "errorRate": 0.41,
      "updatedAt": "…"
    }
  ],
  "total": 1217, "page": 1, "limit": 30
}
```
`imageUrl` is relative to the API origin (prefix it with the API origin, e.g.
`https://api.avtofast.uz`) or null. `hardest` sorts by `errorRate` among
questions with at least 20 attempts. `status` is `published | archived`.

### `GET /v1/admin/questions/:id`
One item, same shape.

### `POST /v1/admin/questions`
```json
{
  "category": "signs_warning",
  "prompt": "…",
  "choices": [ { "text": "…" }, { "text": "…" }, { "text": "…" } ],
  "correctIndex": 1,
  "explanation": "…",
  "reference": "YHQ 1-ilova",
  "imageUrl": "/medias/questions/upload_….webp"
}
```
2–6 choices; `correctIndex` is 0-based. `201` with the created item.

### `PATCH /v1/admin/questions/:id`
Any subset of the POST fields; `choices` and `correctIndex` go together.
`200` with the updated item.

### `DELETE /v1/admin/questions/:id`
Archives the question (it stops appearing to learners; answers already given
stay). `200 { "status": "archived" }`. `POST /v1/admin/questions/:id/restore`
undoes it.

### `POST /v1/admin/media`
`multipart/form-data` with one `file` (JPEG, PNG, WebP or GIF, ≤ 5 MB).
`201 { "url": "/medias/questions/upload_….webp" }`.

## Plans (tariffs)

### `GET /v1/admin/plans`
```json
{ "items": [ { "id": 1, "code": "week", "title": "Haftalik", "description": "",
               "durationDays": 7, "priceUzs": 49000, "active": true,
               "highlight": false, "sortOrder": 1 } ] }
```
### `POST /v1/admin/plans`
Body: the item without `id`. `201` with the item. `code` is unique, `[a-z0-9_]`.
### `PATCH /v1/admin/plans/:id`
Any subset. `200` with the item.
### `DELETE /v1/admin/plans/:id`
Deactivates (`active: false`); plans are never hard-deleted because payments
refer to them. `200` with the item.

### `GET /v1/plans` (public, no auth)
Active plans, sorted, for the learner app's paywall. Same item shape.

## Translations (Uzbek Cyrillic, Russian, Karakalpak)

The Uzbek (Latin) bank is the official text. `locale` is `uz-Cyrl-UZ`, `ru`
or `kaa`.

- Official translations come from Prepdrive, the exam bank's publisher, which
  has Cyrillic and Russian editions: `go run ./cmd/import-translations`
  (add `-update-uz` to take its corrections of the Uzbek text too, and
  `-fill-cyrillic` to transliterate the few questions it has no Cyrillic
  version of). Prepdrive has no Karakalpak questions.
- The rest can be machine-translated (`go run ./cmd/translate -locale ru`,
  `-locale kaa`) and checked by a person here.

Learners see a translated question as soon as it has any translation; until
then they see the Uzbek one.

States: `missing` (no translation yet), `official` (published by Prepdrive),
`machine` (AI translation or transliteration, not checked), `approved`
(checked by an admin). An admin's edit of an official translation saves it as
`approved`; the importer never overwrites `approved`.

### `GET /v1/admin/translations?locale=ru&status=&q=&page=1&limit=20`
`status` filters by `missing | official | machine | approved` (empty: all). `q` searches
both texts or matches a question id exactly. Ordered by question.
```json
{
  "items": [
    {
      "questionId": "pd_2132",
      "category": "signs_warning",
      "imageUrl": "/medias/questions/x.webp",
      "correctChoiceId": "b",
      "status": "machine",
      "source": { "prompt": "…", "choices": [ { "id": "a", "text": "…" } ], "explanation": "…" },
      "target": { "prompt": "…", "choices": [ { "id": "a", "text": "…" } ], "explanation": "…" }
    }
  ],
  "total": 1216, "page": 1, "limit": 20,
  "progress": { "total": 1228, "missing": 0, "official": 1193, "machine": 20, "approved": 15 }
}
```
`target` is `null` when `status` is `missing`. Choices are in the same order
on both sides; `correctChoiceId` marks the right one on both.

### `GET /v1/admin/translations/:questionId?locale=ru`
One item, same shape.

### `PUT /v1/admin/translations/:questionId`
```json
{ "locale": "ru", "prompt": "…", "choices": ["…", "…"], "explanation": "…", "status": "approved" }
```
`choices` must have exactly as many entries as the Uzbek question, in its
order. `status` is `approved` (checked) or `machine` (saved but not yet
checked). `200` with the updated item; `422 VALIDATION_FAILED` with field
messages (`prompt`, `choices`, `explanation`, `status`).

## Payments (card transfer through the bot)

A learner picks a tariff in the bot, gets the card, transfers the money and
sends the receipt; an admin confirms it here. Links that open the tariffs at
once: `t.me/avtofast_bot?start=premium`, with a tariff
`?start=premium_month`, with a tag for an ad `?start=premium_instagram` (kept
as the learner's `start_source`). Nothing is on sale until a card is set.

States: `waiting` (has the card, no receipt yet), `review` (receipt to check),
`approved`, `rejected`. A new receipt after a rejection reopens the payment.

### `GET /v1/admin/payments?status=review&page=1&limit=50`
`review` is oldest receipt first, the others newest first. `counts` has the
number in every state.
```json
{
  "items": [
    {
      "id": "cpay_01J…", "user": { "id": "usr_…", "displayName": "Ali" }, "username": "ali", "phone": "+998…",
      "planCode": "month", "durationDays": 30, "amountUzs": 119000, "status": "review",
      "receiptMime": "image/jpeg", "receiptAt": "…", "receiptReused": false,
      "rejectReason": "", "decidedAt": null, "createdAt": "…", "premiumUntil": null
    }
  ],
  "total": 1, "page": 1, "limit": 50,
  "counts": { "waiting": 3, "review": 1, "approved": 12, "rejected": 0 }
}
```
`receiptReused`: the very same file was sent for another payment too.

### `GET /v1/admin/payments/:id/receipt`
The photo or PDF itself, fetched from Telegram.

### `POST /v1/admin/payments/:id/approve`
Gives the days once, records the revenue and tells the learner. Works from any
state but `approved` (`409 ALREADY_DECIDED`).

### `POST /v1/admin/payments/:id/reject`
`{ "reason": "…" }` (optional, up to 300 characters; the learner sees it).
Both answer `{ "payment": {…}, "notified": true }`; `notified` is false when the
bot could not write to the learner.

### `GET` / `PUT /v1/admin/payment-card`
`{ "card": { "number": "16 digits", "holder": "…" } }`, `null` until set. `PUT`
takes `{ "number", "holder" }`.
