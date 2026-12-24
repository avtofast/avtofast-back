# Payments (WLCM: Payme, Click, Uzum)

One-time purchases of Premium days; no automatic renewal, no card numbers on
our side. Gateway docs: https://docs.wlcm.uz

1. The app reads `GET /v1/plans`; `providers` lists the ways to pay and is
   empty while WLCM is not configured.
2. `POST /v1/billing/payments { planId, provider, telegram }` saves a `pending`
   payment with the plan's price and days, opens a WLCM order and answers
   `{ id, status, checkoutUrl }`. Guests get `403 SIGN_IN_REQUIRED`.
3. The learner pays on `checkoutUrl` and comes back to
   `https://app.avtofast.uz/?payment=<id>` (browser) or to the bot (Mini App).
4. WLCM calls `POST /v1/webhooks/wlcm`. The signature is checked with
   `WLCM_WEBHOOK_SECRET`, then the order number and the amount against our row.
   Paid: the days are added after any Premium still left. Cancelled after being
   paid: the same days are taken back.
5. The app polls `GET /v1/billing/payments/:id`. While the payment waits, that
   call also asks WLCM, and the API asks about every waiting payment of the last
   24 hours each 5 minutes, so a lost webhook does not lose a payment.

Amounts: tiyin in the checkout request, so'm everywhere else.

## Setting it up

In `/opt/avtofast/.env`: `WLCM_API_KEY`, `WLCM_API_SECRET` (from WLCM, for
Avtofast's own account) and `WLCM_WEBHOOK_SECRET` (`openssl rand -hex 32`).
Restart the API, then once:

    docker exec avtofast_api /app/bin/wlcm check
    docker exec avtofast_api /app/bin/wlcm webhook

Not done here: fiscal receipts (`/fiscalization/register`).
