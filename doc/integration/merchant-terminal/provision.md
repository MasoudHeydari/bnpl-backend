# فلو Provision (ایجاد Terminal و اولین API Key)

> برگشت به [فهرست](README.md)

## هدف

برای Merchant احرازشدهٔ پنل، یک Terminal بسازد، `terminal_id` عمومی تولید کند، اولین Credential را فعال کند، Permissionهای پارتنر را seed کند، و **یک‌بار** plaintext `api_key` را برگرداند.

## API

| | |
| --- | --- |
| Method / Path | `POST /api/v1/merchant/outlets/{external_outlet_id}/terminal` |
| Auth | Gateway JWT برای احراز کاربر و Merchant Workspace برای تعیین پذیرنده و شعب مجاز |
| Permission | `bnpl:merchantterminals:manage:merchant` |
| Header الزامی | `Idempotency-Key` (۱..۱۲۸ کاراکتر) |
| Body | JSON الزامی: `{"purchase_channel":"online"}` یا `{"purchase_channel":"pos"}` |

کانال را خودِ درخواست‌کننده برای همان شعبه انتخاب می‌کند. سرور آن را حدس نمی‌زند و مقدار پیش‌فرض ندارد. `payment_link` کانال ترمینال نیست. فیلد حذف‌شده یا مقدار خارج از فهرست، `422 VALIDATION_FAILED` می‌گیرد؛ بدنهٔ خالی، JSON خراب یا نوع نادرست، `400 INVALID_ARGUMENT` می‌گیرد.

## پیش‌شرط‌ها

- پروفایل Merchant وجود داشته باشد و `status=active` باشد.
- شعبه در دامنهٔ Workspace باشد، برای کانال انتخاب‌شده تأیید لازم را داشته باشد و هنوز Terminal نداشته باشد؛ یا درخواست، بازپخش دقیق در بازهٔ مجاز باشد.

## مراحل (موفق، اولین بار)

```mermaid
sequenceDiagram
  participant UI as Merchant Panel
  participant API as BNPL REST
  participant UC as merchantterminaluc
  participant DB as Postgres

  UI->>API: POST /merchant/outlets/{external_outlet_id}/terminal + Idempotency-Key + purchase_channel
  API->>UC: Provision(external_merchant_id, external_outlet_id, channel, key)
  UC->>DB: Tx begin
  UC->>DB: Load active merchant profile
  UC->>DB: Lock the authorized outlet and look up its terminal
  UC->>DB: Generate terminal_id + API key
  UC->>DB: INSERT terminal + credential(v1, active)
  UC->>DB: ReplacePermissions (partner seed)
  UC->>DB: INSERT issuance_delivery (encrypted key)
  UC->>DB: Consume delivery
  UC-->>API: terminal_id, credential_id, api_key, expires_at
  API-->>UI: 201 + api_key (show-once)
  Note over UI: Copy امن و انتقال به Backend پارتنر
```

جزئیات داخلی:

1. پذیرنده از Merchant Workspace معتبر خوانده می‌شود؛ شعبهٔ درخواست‌شده باید در دامنهٔ همین Workspace باشد. شناسهٔ کاربرِ احرازشده از Identity Service می‌آید و شناسهٔ پذیرنده نیست.
2. `Idempotency-Key` با پیشوند داخلی `provision:` ذخیره می‌شود.
3. `terminal_id` عددی بزرگ تولید می‌شود؛ در UI به‌صورت **string** نگه دارید.
4. API Key با HMAC pepper شده hash می‌شود؛ plaintext فقط در SecretBox برای Replay TTL رمز می‌شود.
5. Permissionهای اولیهٔ پارتنر روی `merchant_terminal_permissions` نوشته می‌شوند.

## Idempotent Replay

اگر شعبه از قبل Terminal دارد **و** همان `Idempotency-Key` و همان `purchase_channel` به delivery همان Provision اشاره کنند **و** هنوز داخل `issuance_delivery_ttl` باشد **و** credential مربوطه هنوز `active` باشد:

- همان `terminal_id` و همان `api_key` برمی‌گردد.
- فیلد `replayed=true`.
- HTTP معمولاً `200`.

در غیر این صورت:

| وضعیت | نتیجه |
| --- | --- |
| Terminal از قبل هست، key دیگر / بدون delivery | Conflict «already provisioned» |
| Key با fingerprint متفاوت، از جمله تغییر channel | `IDEMPOTENCY_CONFLICT` |
| Replay بعد از TTL / scrub / rotate | `IDEMPOTENCY_CONFLICT` / unavailable |
| Merchant غیرفعال | Forbidden / not active |
| پروفایل نیست | Not found |

## پاسخ نمونه (شکل)

```json
{
  "external_merchant_id": "8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c",
  "terminal_id": "4829174650293817",
  "credential_id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
  "credential_version": 1,
  "api_key": "bnpl_…",
  "created_at": "2026-08-09T12:00:00Z",
  "api_key_replayable_until": "2026-08-10T12:00:00Z",
  "replayed": false
}
```

## نکات امنیتی UI

- کلید را یک‌بار Reveal/Copy کنید؛ در Redux، LocalStorage، Analytics ذخیره نکنید.
- بعد از بستن UI، بازیابی فقط با [Rotate](rotate.md) ممکن است.
- `GET` بعدی کلید را برنمی‌گرداند → [get.md](get.md).

## مرجع کد

- Use case: `pkg/core/usecase/merchantterminaluc/provision.go`
- HTTP: `pkg/adapter/restful/gin/merchantterminalrs/provision.go`
- Permissions seed: `pkg/core/merchantterminal/permissions.go`
