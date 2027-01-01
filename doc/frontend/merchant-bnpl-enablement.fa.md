# فعال‌سازی BNPL در پنل Merchant

> **مخاطب:** تیم Frontend پنل Merchant.  
> **زبان:** فارسی.  
> **قرارداد:** مسیرها و فیلدهای این سند از REST فعلی Backend گرفته شده‌اند.  
> **پیشوند API:** `/api/v1`. نام سرویس را به مسیر اضافه نکنید.  
> **منبع مکمل:** [راهنمای کلی اتصال Frontend](bnpl-frontend.fa.md)، [هماهنگی FRONTEND-003](../coordination/frontend/README.md#frontend-003)، [پنل و Workspace](../integration/merchant/README.md).

این سند جریان ثبت، پیگیری و تکمیل پیش‌نیازهای BNPL برای پذیرنده را شرح می‌دهد. پذیرنده با پنل خودش فروش اعتباری را «روشن» نمی‌کند. پنل درخواست را ثبت می‌کند، وضعیت را نشان می‌دهد، توافق‌نامه را می‌خواند و می‌پذیرد، و بعداً طرح یا کانال اضافه می‌خواهد. تأیید درخواست، صدور توافق‌نامه، شرایط تجاری، تصمیم صلاحیت و فعال‌سازی پروفایل کار ادمین BNPL است.

---

## ۱. آنچه پنل باید بداند

1. **ثبت درخواست، فروش را فعال نمی‌کند.** حتی تأیید درخواست فقط پروفایل BNPL را در وضعیت `pending_review` می‌سازد.
2. **فعال‌سازی کار ادمین است.** تا پروفایل `active` نشود، `local_ready` خاموش می‌ماند.
3. **`local_ready=true` مجوز فروش نیست.** این پرچم فقط می‌گوید پیش‌نیازهای محلی BNPL برقرارند. آمادگی تسویه در پاسخ همیشه `unknown` است و نباید موفق نشان داده شود.
4. **چهار وضعیت کاتالوگ را با هم قاطی نکنید:**
   - قابل انتخاب برای درخواست اول: `selectable_for_initial_participation`
   - قابل درخواست صلاحیت اضافه بعد از پروفایل: `rule.requestable` در طرح، و `requestable` در کانال
   - نسخهٔ دقیق طرح تأیید شده: `approved`
   - طرح برای فروش محلی فعال است: `enabled`
5. **فهرست خالی خطای 404 نیست.** نبود درخواست، توافق‌نامه یا Outlet با HTTP 200 و آرایهٔ خالی یا پرچم `exists=false` برمی‌گردد. 404 فقط برای منبع مشخصی است که آدرس‌دهی شده و وجود ندارد.
6. **مرورگر هدرهای مورد اعتماد را نسازد.** Gateway هویت و Workspace را تزریق می‌کند. اگر پنل مستقیم به BNPL وصل شود (مثلاً محیط توسعه)، همان هدرهای تزریقی Gateway باید از طریق درگاه معتبر بیایند.

---

## ۲. احراز هویت و Workspace

همهٔ مسیرهای این سند پشت Gateway هستند و به Terminal Key یا Partner API مربوط نیستند.

### ۲.۱ هدرهای Actor

Gateway این‌ها را تزریق می‌کند:

| هدر | معنی |
| --- | --- |
| `x-auth-subject-id` | Subject احرازشدهٔ Identity Service (UUID) |
| `x-auth-tenant-id` | Tenant (UUID) |
| `x-auth-context-id` | Context کسب‌وکار (UUID) |
| `x-auth-permissions` | فهرست Permissionها، جداشده با ویرگول |

Merchant ID با Subject ID یکی نیست. پنل نباید `x-auth-subject-id` را به‌عنوان شناسهٔ پذیرنده بفرستد یا در Body بگذارد.

### ۲.۲ هدرهای Workspace پذیرنده

| هدر | معنی |
| --- | --- |
| `x-auth-merchant-id` | `external_merchant_id` سرویس Merchant (UUID) |
| `x-auth-outlet-scope` | `ALL_OUTLETS` یا `SELECTED_OUTLETS` |
| `x-auth-outlet-ids` | آرایهٔ JSON از UUIDهای Outlet؛ برای `ALL_OUTLETS` باید `[]` باشد. CSV مجاز نیست. |

عملیات سراسری پنل BNPL فقط با `ALL_OUTLETS` کار می‌کند. دارندهٔ `SELECTED_OUTLETS` فقط کاتالوگ عمومی داخل پنل را می‌بیند، نه صلاحیت و آمادگی سراسری پذیرنده، و نمی‌تواند درخواست ثبت کند یا توافق‌نامه ببیند.

### ۲.۳ Permissionهای پنل برای این جریان

| Permission | کاربرد |
| --- | --- |
| `bnpl:merchant:participations:submit:merchant` | ثبت درخواست مشارکت |
| `bnpl:merchant:participations:read:merchant` | خواندن وضعیت، فهرست و جزئیات درخواست |
| `bnpl:merchant:financingeligibilities:read:merchant` | خواندن کاتالوگ طرح‌ها |
| `bnpl:merchant:financingeligibilities:request:merchant` | درخواست صلاحیت طرح بعد از پروفایل |
| `bnpl:merchant:purchasechanneleligibilities:read:merchant` | خواندن کاتالوگ کانال‌ها |
| `bnpl:merchant:purchasechanneleligibilities:request:merchant` | درخواست صلاحیت کانال بعد از پروفایل |
| `bnpl:agreements:read:merchant` | فهرست، جزئیات و PDF توافق‌نامه |
| `bnpl:agreements:accept:merchant` | پذیرش توافق‌نامه |
| `bnpl:merchantprofile:read:merchant` | خواندن پروفایل BNPL بعد از تأیید درخواست |
| `bnpl:outlets:read:merchant` | فهرست Outletها برای انتخاب اختیاری در درخواست |

Permission خواندن از ثبت جداست. وجود `next_actions` در وضعیت، مجوز اجرای آن اقدام نیست.

---

## ۳. پاکت پاسخ

### ۳.۱ موفقیت JSON

به‌جز دانلود PDF توافق‌نامه، پاسخ‌های موفق این شکل را دارند:

```json
{
  "data": {},
  "meta": {
    "status": "success",
    "code": "MERCHANT_PARTICIPATION_RETRIEVED",
    "message": "...",
    "http_status_code": 200,
    "timestamp": "2026-12-21T10:00:00Z",
    "trace_id": "...",
    "request_id": "..."
  }
}
```

`meta.message` محلی‌سازی می‌شود و قرارداد پایدار نیست. تصمیم UI را روی `meta.code`، HTTP status و فیلدهای `data` بگذارید.

کدهای موفقیت این جریان:

| کد | مسیر |
| --- | --- |
| `MERCHANT_PARTICIPATION_SUBMITTED` | ثبت درخواست |
| `MERCHANT_PARTICIPATION_RETRIEVED` | خواندن وضعیت، فهرست، جزئیات |
| `MERCHANT_ELIGIBILITY_REQUESTED` | درخواست صلاحیت طرح یا کانال |
| `MERCHANT_ELIGIBILITY_RETRIEVED` | خواندن کاتالوگ |
| `AGREEMENT_RETRIEVED` | فهرست و جزئیات توافق‌نامه |
| `AGREEMENT_ACCEPTED` | پذیرش توافق‌نامه |
| `MERCHANT_PROFILE_RETRIEVED` | `GET /merchant` |

### ۳.۲ خطا

```json
{
  "code": "VALIDATION_FAILED",
  "message": "...",
  "trace_id": "...",
  "details": {
    "fields": ["requested_financing_plan_codes"],
    "violations": [
      {
        "code": "INVALID_ARGUMENT",
        "message": "...",
        "fields": ["requested_financing_plan_codes"]
      }
    ]
  }
}
```

| HTTP | معنی رایج برای این جریان |
| --- | --- |
| 400 / 422 | Body یا هدر نامعتبر |
| 401 | Actor یا Workspace ناقص |
| 403 | Permission یا Scope ناکافی؛ برای پذیرش، نبود اختیار امضا |
| 404 | منبع مشخص پیدا نشد؛ برای `GET /merchant` یعنی پروفایل BNPL هنوز ساخته نشده |
| 409 | تعارض وضعیت: درخواست باز قبلی، پروفایل هنوز تأیید نشده، طرح غیرقابل درخواست، سند عوض شده |
| 409 با کد ایدمپوتنسی | همان `command_id` با ورودی متفاوت |

در خطا، پیام Backend را عیناً به کاربر نهایی نشان ندهید مگر پیام محلی‌شدهٔ امن باشد. `trace_id` را برای پشتیبانی نگه دارید.

### ۳.۳ تکرار فرمان

فرمان‌های نوشتن ایدمپوتنت‌اند. برای یک کلیک کاربر یک UUID بسازید و در retry همان را بفرستید.

| فرمان | محل شناسه |
| --- | --- |
| ثبت مشارکت | `command_id` در Body؛ `idempotency_key` اختیاری حداکثر ۱۲۸ نویسه |
| درخواست طرح مالی | `command_id` در Body |
| درخواست کانال | هدر `Idempotency-Key` با UUID متعارف |
| پذیرش توافق‌نامه | `command_id` در Body |

Replay موفق:

- ثبت مشارکت: HTTP 200 و `replayed=true` (اولین موفقیت 201 است)
- درخواست طرح/کانال: HTTP 200 و `replayed=true` (اولین موفقیت 201 است)
- پذیرش توافق‌نامه: HTTP 200؛ اگر همان Signer قبلاً همان سند را پذیرفته باشد `replayed=true`

---

## ۴. جریان صفحه به صفحه

```text
ورود به بخش BNPL
    │
    ├─ GET /merchant/participation/status          ← صفحهٔ اصلی وضعیت
    ├─ GET /merchant/financing-eligibilities        ← کاتالوگ طرح
    ├─ GET /merchant/purchase-channel-eligibilities  ← کاتالوگ کانال
    │
    ├─ اگر درخواست ثبت نشده:
    │     انتخاب حداقل یک طرح و یک کانال
    │     Outlet اختیاری از GET /merchant/outlets
    │     POST /merchant/participation-requests
    │
    ├─ اگر submitted / under_review: فقط پیگیری
    │
    ├─ اگر rejected / withdrawn و درخواست باز نیست: امکان ثبت دوباره
    │
    ├─ بعد از تأیید درخواست (پروفایل ساخته شده):
    │     GET /merchant                            ← پروفایل؛ قبل از تأیید 404 است
    │     GET /merchant/agreements
    │     GET /merchant/agreements/{agreement_id}/document
    │     POST /merchant/agreements/{agreement_id}/accept
    │     در صورت نیاز POST صلاحیت طرح یا کانال اضافه
    │
    └─ منتظر اقدام ادمین: بررسی، توافق‌نامه، شرایط تجاری، صلاحیت، فعال‌سازی
```

صفحهٔ وضعیت را منبع حقیقت UI قرار دهید. بعد از هر فرمان موفق، وضعیت را دوباره بخوانید.

---

## ۵. جدول APIهای پنل Merchant

همهٔ مسیرها Workspace معتبر می‌خواهند. ستون Scope یعنی `ALL_OUTLETS` الزامی است.

| Method | Path | Permission | Scope سراسری | قبل از پروفایل |
| --- | --- | --- | --- | --- |
| `GET` | `/api/v1/merchant/participation/status` | participations:read | بله | بله، 200 |
| `GET` | `/api/v1/merchant/financing-eligibilities` | financing:read | خیر | بله |
| `GET` | `/api/v1/merchant/purchase-channel-eligibilities` | channel:read | خیر | بله |
| `POST` | `/api/v1/merchant/participation-requests` | participations:submit | بله | بله |
| `GET` | `/api/v1/merchant/participation-requests` | participations:read | بله | بله، فهرست خالی مجاز |
| `GET` | `/api/v1/merchant/participation-requests/{request_id}` | participations:read | بله | بله |
| `GET` | `/api/v1/merchant/outlets` | outlets:read | طبق Scope | بله، فهرست خالی اگر هنوز projection نیست |
| `GET` | `/api/v1/merchant` | merchantprofile:read | Workspace | خیر؛ قبل از تأیید 404 |
| `GET` | `/api/v1/merchant/agreements` | agreements:read | بله | فهرست خالی |
| `GET` | `/api/v1/merchant/agreements/{agreement_id}` | agreements:read | بله | 404 |
| `GET` | `/api/v1/merchant/agreements/{agreement_id}/document` | agreements:read | بله | 404 |
| `POST` | `/api/v1/merchant/agreements/{agreement_id}/accept` | agreements:accept | بله | 404 |
| `POST` | `/api/v1/merchant/financing-eligibilities` | financing:request | بله | خیر؛ 409 |
| `POST` | `/api/v1/merchant/purchase-channel-eligibilities` | channel:request | بله | خیر؛ 409 |

مسیرهای `/admin/**` مال پنل ادمین BNPL هستند و پنل Merchant نباید آن‌ها را صدا بزند. فهرست کوتاه در بخش ۱۲ آمده است.

---

## ۶. کاتالوگ طرح مالی

### `GET /api/v1/merchant/financing-eligibilities`

حتی قبل از پروفایل BNPL کار می‌کند. پروفایل نمی‌سازد. کاتالوگ خالی HTTP 200 با `data: []` است.

`data` آرایه است. هر عضو:

```json
{
  "selectable_for_initial_participation": true,
  "plan": {
    "id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
    "code": "pay_in_4_upfront",
    "name": "Pay in 4 with first installment at purchase",
    "credit_kind": "pay_in_installments"
  },
  "installment_count": 4,
  "rule": {
    "visible": true,
    "requestable": false
  },
  "eligibility": null,
  "financing_plan_version_id": "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d",
  "approved": false,
  "enabled": false
}
```

قواعد نمایش:

| فیلد | معنی برای UI |
| --- | --- |
| `plan.code` | مقداری که در `requested_financing_plan_codes` می‌رود |
| `plan.name` | نام نمایشی طرح |
| `installment_count` | تعداد اقساط نسخهٔ جاری |
| `financing_plan_version_id` | نسخهٔ دقیقی که بعداً برای صلاحیت اضافه باید فرستاده شود |
| `selectable_for_initial_participation` | برای چک‌باکس درخواست اول استفاده کنید |
| `rule.requestable` | فقط برای صلاحیت اضافه بعد از پروفایل. قبل از پروفایل معمولاً `false` است |
| `approved` | همان نسخه برای این پذیرنده تأیید شده |
| `enabled` | طرح برای فروش محلی آماده است؛ هنوز مجوز فروش نیست |
| `eligibility` | اگر صلاحیت ثبت شده باشد؛ وگرنه غایب یا null |

طرحی که دیده می‌شود ممکن است برای درخواست صلاحیت اضافه قابل انتخاب نباشد. نمونهٔ شناخته‌شده: طرح ماهانه می‌تواند visible باشد ولی requestable نباشد. نرخ، مدت و مبلغ را پنل نفرستد و از کاربر نگیرد.

اگر Workspace از نوع `SELECTED_OUTLETS` باشد، طرح‌های visible برمی‌گردند ولی پروفایل، `eligibility`، `approved` و آمادگی سراسری بارگذاری نمی‌شوند. این کاربر نباید فرم ثبت یا صفحهٔ وضعیت سراسری را ببیند.

---

## ۷. کاتالوگ کانال خرید

### `GET /api/v1/merchant/purchase-channel-eligibilities`

این مسیر **کاتالوگ سه کانال** را برمی‌گرداند، نه فقط ردیف‌های صلاحیت. قبل از پروفایل هم سه کانال را نشان دهید.

```json
[
  {
    "purchase_channel": "pos",
    "selectable_for_initial_participation": true,
    "requestable": false
  },
  {
    "purchase_channel": "online",
    "selectable_for_initial_participation": true,
    "requestable": false
  },
  {
    "purchase_channel": "payment_link",
    "selectable_for_initial_participation": true,
    "requestable": false
  }
]
```

مقادیر مجاز: `pos`، `online`، `payment_link`.

بعد از پروفایل و با Scope سراسری، اگر صلاحیتی ثبت شده باشد فیلد `eligibility` می‌آید:

```json
{
  "id": "...",
  "merchant_profile_id": "...",
  "purchase_channel": "pos",
  "status": "requested",
  "requested_at": "2026-12-05T10:00:00Z",
  "decided_at": null,
  "updated_at": "2026-12-05T10:00:00Z"
}
```

وضعیت صلاحیت: `requested`، `approved`، `suspended`، `revoked`، `rejected`.

`requestable` بعد از پروفایل و اگر وضعیت پروفایل پایانی نباشد true می‌شود، مگر اینکه صلاحیت فعلی `requested`، `approved` یا `suspended` باشد. بعد از `rejected` یا `revoked` دوباره قابل درخواست است.

با `SELECTED_OUTLETS` فقط سه کانال با `selectable_for_initial_participation=true` و بدون صلاحیت سراسری برمی‌گردد.

---

## ۸. ثبت درخواست مشارکت

### `POST /api/v1/merchant/participation-requests`

هویت پذیرنده از Workspace می‌آید. در Body شناسهٔ پذیرنده نفرستید.

```json
{
  "command_id": "0d5f2d0e-3b0c-4b1e-9a77-6b2f4c1f9a10",
  "idempotency_key": "merchant-onboarding-2026-12",
  "requested_financing_plan_codes": ["pay_in_4_upfront"],
  "requested_purchase_channels": ["pos", "online"],
  "requested_external_outlet_ids": ["6ba7b811-9dad-11d1-80b4-00c04fd430c8"],
  "applicant_notes": "Opening a second branch in Tehran"
}
```

قواعد بدنه:

| فیلد | الزام |
| --- | --- |
| `command_id` | UUID الزامی |
| `idempotency_key` | اختیاری، حداکثر ۱۲۸ نویسه؛ اگر خالی باشد از `command_id` ساخته می‌شود |
| `requested_financing_plan_codes` | حداقل ۱ و حداکثر ۵۰ کد یکتا. فهرست خالی رد می‌شود |
| `requested_purchase_channels` | حداقل ۱ کانال یکتا از سه مقدار مجاز. فهرست خالی رد می‌شود |
| `requested_external_outlet_ids` | اختیاری، حداکثر ۵۰۰ UUID یکتا. خالی یعنی Outlet خاصی انتخاب نشده |
| `applicant_notes` | اختیاری، حداکثر ۲۰۰۰ نویسه |

فقط کد طرحی را بفرستید که `selectable_for_initial_participation=true` دارد. Backend ساختار فهرست را چک می‌کند؛ انتخاب UI باید از کاتالوگ باشد.

یک پذیرنده هم‌زمان فقط یک درخواست باز (`submitted` یا `under_review`) دارد. ثبت دوم با فرمان جدید 409 می‌دهد. بعد از `rejected` یا `withdrawn`، اگر درخواست بازی نمانده باشد، ثبت دوباره ممکن است.

پاسخ موفق:

```json
{
  "request": {
    "id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
    "status": "submitted",
    "payload": {
      "requested_financing_plan_codes": ["pay_in_4_upfront"],
      "requested_purchase_channels": ["online", "pos"],
      "requested_external_outlet_ids": [],
      "applicant_notes": ""
    },
    "created_at": "2026-12-05T10:00:00Z",
    "updated_at": "2026-12-05T10:00:00Z"
  },
  "replayed": false
}
```

وضعیت‌های درخواست: `submitted`، `under_review`، `approved`، `rejected`، `withdrawn`. سه تای آخر پایانی‌اند.

پاسخ مرچنت فیلدهای ادمین مثل `submitted_by`، `actor_kind` و snapshot مرجع را ندارد. `review_notes` و `reviewed_at` بعد از بررسی ممکن است بیایند.

---

## ۹. سابقه و جزئیات درخواست

### `GET /api/v1/merchant/participation-requests`

صفحه‌بندی Keyset، جدیدترین اول.

Query:

| پارامتر | پیش‌فرض |
| --- | --- |
| `limit` | 10، بین 1 تا 99 |
| `after_id` | شناسهٔ آخرین ردیف صفحهٔ قبل |
| `after_created_at` | `created_at` همان ردیف، RFC3339Nano |

صفحهٔ بعد را از `meta.pagination.keyset.next_after_id` و `next_after_created_at` بسازید. Cursor را از ردیف آخر حدس نزنید. فهرست خالی HTTP 200 است.

### `GET /api/v1/merchant/participation-requests/{request_id}`

درخواست پذیرندهٔ دیگر 404 است.

---

## ۱۰. صفحهٔ وضعیت

### `GET /api/v1/merchant/participation/status`

خواندنی است. پذیرندهٔ بدون درخواست هم HTTP 200 می‌گیرد.

نمونه قبل از ثبت:

```json
{
  "participation": { "exists": false },
  "merchant_profile": { "exists": false },
  "agreement": {
    "effective": false,
    "acceptance_required": false
  },
  "financing_plan_eligibilities": [],
  "purchase_channel_eligibilities": [],
  "readiness": {
    "local_ready": false,
    "commercial_terms_ready": false,
    "has_local_selling_outlet": false,
    "settlement_readiness": "unknown"
  },
  "blockers": [
    { "code": "PARTICIPATION_NOT_SUBMITTED" },
    { "code": "MERCHANT_COMMERCIAL_TERMS_REQUIRED" },
    { "code": "SETTLEMENT_READINESS_UNCONFIRMED" }
  ],
  "next_actions": []
}
```

### ۱۰.۱ فیلدهای `data`

| مسیر | معنی |
| --- | --- |
| `participation.exists` | آیا درخواست مرتبط پیدا شده |
| `participation.request_id` | شناسهٔ درخواست جاری برای پیگیری |
| `participation.status` | وضعیت همان درخواست |
| `merchant_profile.exists` | پروفایل BNPL ساخته شده؛ معمولاً بعد از approve |
| `merchant_profile.status` | `pending_review`، `active`، `deactivated`، `suspended`، `terminated` |
| `agreement.status` | وضعیت توافق‌نامهٔ مؤثر یا در انتظار |
| `agreement.effective` | توافق‌نامهٔ همکاری در زمان فعلی مؤثر و با پذیرش‌های لازم است |
| `agreement.acceptance_required` | سند در انتظار پذیرش وجود دارد و برای امضا پیشنهاد می‌شود |
| `agreement.pending_agreement_id` | شناسهٔ سندی که باید خوانده و پذیرفته شود |
| `financing_plan_eligibilities[]` | طرح، نسخه، وضعیت صلاحیت، و `current` برای نسخهٔ جاری منتشرشده |
| `purchase_channel_eligibilities[]` | کانال و وضعیت صلاحیت |
| `readiness.local_ready` | همهٔ گیت‌های محلی برقرارند؛ مجوز فروش نیست |
| `readiness.commercial_terms_ready` | شرایط تجاری معتبر روی پروفایل ثبت شده |
| `readiness.has_local_selling_outlet` | حداقل یک Outlet فروش فعال محلی وجود دارد |
| `readiness.settlement_readiness` | فعلاً همیشه `unknown` |
| `blockers[].code` | مانع پایدار؛ متن را از جدول بخش ۱۰.۳ بسازید |
| `next_actions` | فعلاً فقط ممکن است شامل `review_agreement_for_acceptance` باشد |

اگر پروفایل وجود داشته باشد، وضعیت درخواستِ نمایش‌داده‌شده همان درخواست تأییدشدهٔ حاکم است، حتی اگر بعداً درخواست دیگری ثبت یا رد شده باشد. سابقهٔ کامل را از فهرست Participations بگیرید.

`local_ready` فقط وقتی true است که درخواست تأیید شده، پروفایل `active`، وضعیت تجاری قابل قبول، توافق‌نامه مؤثر، حداقل یک طرح مالی واجد شرایط در سقف مدت، کانال سازگار با Outlet فروش، و شرایط تجاری آماده باشد.

### ۱۰.۲ `review_agreement_for_acceptance`

اگر این مقدار در `next_actions` بود:

1. با `agreement.pending_agreement_id` به صفحهٔ توافق‌نامه بروید.
2. PDF را نشان دهید.
3. دکمهٔ پذیرش را فقط برای کاربری بگذارید که Permission پذیرش دارد.
4. وجود این action به‌تنهایی اختیار امضا نیست. پذیرش ممکن است به‌خاطر نبود Signing Authority با 403 رد شود.

### ۱۰.۳ پیام پیشنهادی برای `blockers`

متن را با کد کلید کنید، نه با پیام سرور.

| کد | پیشنهاد نمایش |
| --- | --- |
| `PARTICIPATION_NOT_SUBMITTED` | هنوز درخواست BNPL ثبت نشده است. |
| `PARTICIPATION_PENDING_REVIEW` | درخواست در انتظار بررسی است. |
| `PARTICIPATION_REJECTED` | درخواست رد شده است. در صورت امکان توضیح بررسی را از جزئیات درخواست نشان دهید. |
| `PARTICIPATION_WITHDRAWN` | درخواست پس گرفته شده است. |
| `PARTICIPATION_ACTIVATION_REQUIRED` | درخواست تأیید شده؛ فعال‌سازی فروش هنوز انجام نشده است. |
| `MERCHANT_PARTICIPATION_SUSPENDED` | مشارکت BNPL این پذیرنده تعلیق شده است. |
| `MERCHANT_PROFILE_TERMINATED` | رابطهٔ BNPL این پذیرنده خاتمه یافته است. |
| `MERCHANT_COMMERCIAL_STATUS_NOT_ACTIVE` | وضعیت تجاری پذیرنده برای فروش BNPL فعال نیست. |
| `AGREEMENT_ACCEPTANCE_REQUIRED` | توافق‌نامه آمادهٔ مطالعه و پذیرش است. |
| `EFFECTIVE_AGREEMENT_REQUIRED` | توافق‌نامهٔ مؤثر وجود ندارد. صدور سند کار ادمین است. |
| `MERCHANT_COMMERCIAL_TERMS_REQUIRED` | شرایط تجاری پذیرنده هنوز تأیید نشده است. |
| `FINANCING_ELIGIBILITY_REQUIRED` | هیچ طرح مالی تأییدشده و قابل اجرایی برای این پذیرنده آماده نیست. |
| `FINANCING_TENURE_EXCEEDS_COMMERCIAL_TERMS` | مدت بازپرداخت طرح‌های تأییدشده بیشتر از سقف مجاز پذیرنده است. |
| `SELLING_OUTLET_REQUIRED` | Outlet فروش معتبر برای BNPL پیدا نشد. |
| `PURCHASE_CHANNEL_ELIGIBILITY_REQUIRED` | هیچ کانال خریدی تأیید نشده است. |
| `SELLING_OUTLET_CHANNEL_MISMATCH` | کانال تأییدشده با نوع Outlet فروش فعلی سازگار نیست. |
| `AGREEMENT_CONTRACTING_SUBJECT_MISMATCH` | طرف قرارداد توافق‌نامه با پذیرنده هم‌خوان نیست. |
| `AGREEMENT_LEGAL_ATTRIBUTION_UNCONFIRMED` | انتساب حقوقی توافق‌نامه تأیید نشده است. |
| `MERCHANT_CONTRACTING_SUBJECT_UNCONFIRMED` | طرف فعلی قرارداد پذیرنده مشخص نیست. |
| `MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE` | اطلاعات پذیرنده هنوز همگام نشده است. |
| `SETTLEMENT_READINESS_UNCONFIRMED` | آمادگی تسویه هنوز تأیید نشده است. |

برای `MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE` نگویید «طرف قرارداد عوض شده» یا «درخواست رد شده». طرح‌های منتشرشده و تأییدهای قبلی قابل نمایش می‌مانند، ولی `agreement.effective`، `local_ready` و `enabled` طرح خاموش‌اند و سند جایگزین نامعتبر برای پذیرش پیشنهاد نمی‌شود. بعد از همگام‌سازی، وضعیت را دوباره بخوانید.

`SETTLEMENT_READINESS_UNCONFIRMED` همیشه به فهرست مانع اضافه می‌شود. حتی اگر بقیهٔ مانع‌ها خالی باشند، تسویه را موفق نشان ندهید.

سازگاری کانال و Outlet:

- `pos` به Outlet فیزیکی فعال نیاز دارد
- `online` به Outlet مجازی/آنلاین فعال نیاز دارد
- `payment_link` با Outlet فیزیکی یا مجازی فعال کافی است
- Outlet فقط‌آماده‌سازی سفارش فروش محسوب نمی‌شود

---

## ۱۱. توافق‌نامه

پیش‌نیاز دیدن توافق‌نامه: پروفایل BNPL بعد از تأیید درخواست، Permission خواندن، و `ALL_OUTLETS`. قبل از پروفایل فهرست خالی است.

پیش‌نویس (`draft`) به پذیرنده نشان داده نمی‌شود. پذیرنده توافق‌نامه تولید نمی‌کند.

### ۱۱.۱ فهرست

`GET /api/v1/merchant/agreements`

Query اختیاری `status`: `pending_acceptance`، `active`، `suspended`، `expired`، `terminated`. مقدار نامعتبر 400 است.

`data` آرایه است. فیلدهای مهم برای UI:

| فیلد | کاربرد |
| --- | --- |
| `id` | شناسه برای جزئیات، PDF و پذیرش |
| `agreement_type` | برای این جریان معمولاً `merchant_cooperation` |
| `status` | وضعیت سند |
| `template_version` | باید در پذیرش عیناً فرستاده شود |
| `document_sha256` | باید در پذیرش عیناً فرستاده شود |
| `document_content_type` | معمولاً `application/pdf` |
| `required_acceptance_count` | تعداد امضای لازم |
| `valid_from` / `valid_until` | پنجرهٔ اعتبار |
| `change_kind` | `initial`، `renewal`، `replacement`، `addendum` |
| `terms_snapshot` | شرایط ثبت‌شده روی سند |
| `party_snapshot` | برای سند همکاری مرچنت ممکن است `{}` باشد؛ شاهد حقوقی خام به پنل داده نمی‌شود |

فیلدهای ادمین مثل `created_by` و `last_decision_id` در پاسخ مرچنت نیستند.

### ۱۱.۲ جزئیات

`GET /api/v1/merchant/agreements/{agreement_id}`

```json
{
  "agreement": { "...": "همان فیلدهای فهرست" },
  "acceptances": [
    {
      "id": "...",
      "agreement_id": "...",
      "signer_subject_id": "...",
      "signing_authority_id": "...",
      "document_sha256": "...",
      "template_version": 1,
      "accepted_at": "2026-12-05T10:10:00Z"
    }
  ]
}
```

سند پذیرندهٔ دیگر یا پیش‌نویس 404 است.

### ۱۱.۳ دانلود PDF

`GET /api/v1/merchant/agreements/{agreement_id}/document`

این پاسخ **پاکت JSON ندارد**. بدنه بایت‌های PDF است.

هدرهای مهم:

| هدر | مقدار |
| --- | --- |
| `Content-Type` | `application/pdf` |
| `Content-Disposition` | `attachment; filename="agreement-{id}.pdf"` |
| `Cache-Control` | `no-store` |
| `X-Document-Sha256` | همان digest سند |

PDF را در حافظه/نمایش امن نشان دهید و در LocalStorage یا Log نگذارید. امضاکننده باید همین سند را ببیند. برای پذیرش، `document_sha256` و `template_version` را از جزئیات توافق‌نامه یا هدر دانلود بردارید و خودتان هش نسازید مگر برای کنترل نمایش.

### ۱۱.۴ پذیرش

`POST /api/v1/merchant/agreements/{agreement_id}/accept`

```json
{
  "command_id": "9b1c2d3e-4f5a-4b6c-8d7e-0f1a2b3c4d5e",
  "document_sha256": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
  "template_version": 1
}
```

| فیلد | قاعده |
| --- | --- |
| `command_id` | UUID الزامی |
| `document_sha256` | دقیقاً ۶۴ نویسهٔ hex |
| `template_version` | عدد ≥ ۱، همان نسخهٔ سند دیده‌شده |

پذیرش یعنی تأیید مشاهدهٔ همان سند، نه امضای گواهی‌محور. Signer همان Subject احرازشده است.

شرایط موفقیت:

- Permission پذیرش
- Workspace سراسری
- پروفایل BNPL موجود
- سند متعلق به همین پذیرنده و در `pending_acceptance`، مگر replay همان Signer
- `document_sha256` و `template_version` دقیقاً مطابق سند صادرشده
- Signing Authority تأییدشده و هنوز معتبر برای همین پذیرنده

نقش پنل یا لاگین به‌تنهایی اختیار امضا نیست. پنل Merchant APIای برای ساختن یا دیدن Signing Authority ندارد؛ این کار ادمین است.

اگر digest یا نسخه با سند فعلی یکی نباشد، 409 برمی‌گردد. UI باید جزئیات و PDF را دوباره بخواند و از کاربر بخواهد سند تازه را ببیند.

پاسخ موفق HTTP 200:

```json
{
  "agreement": { "...": "توافق‌نامه بعد از پذیرش" },
  "acceptance": {
    "id": "...",
    "agreement_id": "...",
    "signer_subject_id": "...",
    "signing_authority_id": "...",
    "document_sha256": "...",
    "template_version": 1,
    "accepted_at": "2026-12-05T10:10:00Z"
  },
  "replayed": false
}
```

بعد از پذیرش همهٔ امضاهای لازم، فعال‌شدن سند و سپس پروفایل هنوز ممکن است منتظر اقدام ادمین بماند. وضعیت را از `GET /merchant/participation/status` بخوانید.

---

## ۱۲. صلاحیت اضافه بعد از پروفایل

درخواست اول فقط طرح و کانال را اعلام می‌کند. بعد از ساخته‌شدن پروفایل، صلاحیت جداگانه درخواست و توسط ادمین تصمیم‌گیری می‌شود.

هر دو POST بدون پروفایل 409 می‌دهند. پنل باید تا `merchant_profile.exists=true` این دکمه‌ها را غیرفعال کند.

### ۱۲.۱ طرح مالی

`POST /api/v1/merchant/financing-eligibilities`

```json
{
  "financing_plan_code": "pay_in_4_upfront",
  "financing_plan_version_id": "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d",
  "command_id": "0d5f2d0e-3b0c-4b1e-9a77-6b2f4c1f9a10"
}
```

نسخه را از همان ردیف کاتالوگ بردارید. طرح باید `rule.requestable=true` داشته باشد.

- اگر همان نسخه از قبل `requested` باشد، همان ردیف با `replayed=true` برمی‌گردد.
- اگر `rejected` یا `revoked` باشد، دوباره `requested` می‌شود.
- اگر `approved` یا `suspended` باشد، 409 است.

### ۱۲.۲ کانال

`POST /api/v1/merchant/purchase-channel-eligibilities`

هدر الزامی: `Idempotency-Key: <uuid>`

```json
{ "purchase_channel": "payment_link" }
```

رفتار تکرار مشابه طرح است: درخواست باز یا تأییدشده replay می‌شود؛ تعلیق 409 است؛ رد یا لغو دوباره باز می‌شود.

پاسخ هر دو:

```json
{
  "eligibility": {
    "id": "...",
    "merchant_profile_id": "...",
    "status": "requested",
    "requested_at": "...",
    "updated_at": "..."
  },
  "replayed": false
}
```

برای طرح، `eligibility` شامل `financing_plan_id` و `financing_plan_version_id` است. برای کانال، `purchase_channel` دارد.

---

## ۱۳. پروفایل و Outlet

### `GET /api/v1/merchant`

قبل از تأیید درخواست 404 است. صفحهٔ شروع BNPL نباید روی این 404 به‌عنوان خطای غیرمنتظره بایستد؛ وضعیت را از `/merchant/participation/status` بخوانید.

بعد از ساخته‌شدن پروفایل:

```json
{
  "external_merchant_id": "8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c",
  "display_name": "Sample Merchant",
  "status": "pending_review",
  "funding_models": [],
  "settlement_models": [],
  "currencies": ["IRR"],
  "max_amount_minor": 500000000,
  "currency": "IRR",
  "max_tenure_months": 12,
  "jurisdiction": "IR",
  "created_at": "...",
  "updated_at": "..."
}
```

`status=active` یعنی پروفایل فعال شده، نه اینکه همهٔ گیت‌های فروش برقرار باشند.

### `GET /api/v1/merchant/outlets`

برای انتخاب اختیاری Outlet در فرم درخواست استفاده کنید. در `requested_external_outlet_ids` مقدار `external_outlet_id` را بفرستید، نه `id` داخلی BNPL.

| فیلد | معنی |
| --- | --- |
| `id` | شناسهٔ داخلی BNPL |
| `external_outlet_id` | شناسهٔ Outlet در سرویس Merchant |
| `display_name` | نام نمایشی کش‌شده |
| `presences` | نوع حضور |
| `order_preparation_only` | اگر true باشد فروش BNPL نیست |
| `status` | وضعیت Outlet |
| `jurisdiction` | حوزه |

اگر پروفایل یا projection هنوز نباشد، فهرست خالی با HTTP 200 طبیعی است. نبود Outlet مانع ثبت درخواست اول نیست؛ مانع فعال‌سازی فروش است.

---

## ۱۴. کارهایی که پنل Merchant انجام نمی‌دهد

این‌ها API ادمین هستند و نباید در پنل پذیرنده پیاده شوند:

| کار | نمونه مسیر ادمین |
| --- | --- |
| بررسی، تأیید، رد، فعال‌سازی، تعلیق درخواست | `POST /api/v1/admin/merchant/participation-requests/{request_id}/review\|approve\|reject\|activate\|suspend` |
| صدور و فعال‌سازی توافق‌نامه | `POST /api/v1/admin/agreements/generate` و `.../activate` |
| مدیریت اختیار امضا | `/api/v1/admin/signing-authorities` |
| تصمیم صلاحیت طرح و کانال | `/api/v1/admin/merchants/{merchant_profile_id}/financing-plans/{financing_plan_id}/eligibility/...` و `/api/v1/admin/merchants/{merchant_profile_id}/purchase-channels/{purchase_channel}/eligibility/...` |
| پیشنهاد و بررسی شرایط تجاری | مسیرهای admin شرایط تجاری |

تأیید درخواست:

- پروفایل را می‌سازد یا به آن وصل می‌کند
- پروفایل را `active` نمی‌کند
- طرح و کانال را خودکار تأیید نمی‌کند
- توافق‌نامه را خودکار صادر نمی‌کند

فعال‌سازی پروفایل هم به‌تنهایی طرح و کانال اعطا نمی‌کند.

---

## ۱۵. مسیرهایی که قرارداد پنل Production نیستند

در بیلد Development ممکن است این‌ها ثبت شوند:

- `/api/v1/merchant/onboarding/draft`
- `/api/v1/merchant/master-agreements`
- `/api/v1/merchant/acceptance-point-annexes/{agreement_id}/accept`

پنل Production فقط مسیرهای بخش ۵ را پیاده کند. پیش‌نویس Development جایگزین `POST /merchant/participation-requests` نیست.

---

## ۱۶. چک‌لیست پیاده‌سازی Frontend

1. صفحهٔ BNPL با `GET /merchant/participation/status` شروع شود و 404 پروفایل را به «هنوز فعال نشده» نگاشت کند.
2. کاتالوگ طرح و کانال حتی قبل از پروفایل لود شود.
3. فرم ثبت حداقل یک طرح با `selectable_for_initial_participation` و حداقل یک کانال بخواهد.
4. Outlet اختیاری باشد و `external_outlet_id` سرویس Merchant فرستاده شود.
5. ثبت، وضعیت، سابقه و توافق‌نامه فقط برای Workspace سراسری نشان داده شوند.
6. `command_id` / `Idempotency-Key` برای هر اقدام کاربر پایدار بماند.
7. بعد از ثبت، UI به حالت انتظار بررسی برود و فروش را فعال نشان ندهد.
8. توافق‌نامه را از PDF واقعی بخواند و پذیرش را با digest و نسخهٔ همان سند بفرستد.
9. `blockers` را با جدول کدها نشان دهد، از جمله مانع همیشگی تسویهٔ نامعلوم.
10. `local_ready` و `enabled` را «مجاز به فروش» ننامد.
11. صلاحیت اضافه را فقط بعد از وجود پروفایل و با نسخهٔ دقیق کاتالوگ بفرستد.
12. مسیرهای Development و admin را در پنل پذیرنده صدا نزند.
13. فهرست خالی را موفقیت بداند.
14. هدرهای `x-auth-*` را در مرورگر به‌عنوان مدرک دسترسی نسازد.

---

## ۱۷. نمونهٔ ترتیب فراخوانی برای پذیرندهٔ تازه

1. `GET /api/v1/merchant/participation/status` → `PARTICIPATION_NOT_SUBMITTED`
2. `GET /api/v1/merchant/financing-eligibilities`
3. `GET /api/v1/merchant/purchase-channel-eligibilities`
4. اختیاری: `GET /api/v1/merchant/outlets`
5. `POST /api/v1/merchant/participation-requests` با طرح و کانال انتخاب‌شده
6. دوباره وضعیت → `PARTICIPATION_PENDING_REVIEW`
7. بعد از اقدام ادمین، وضعیت را تازه کنید
8. اگر `agreement.pending_agreement_id` آمد: جزئیات، PDF، پذیرش
9. اگر طرح یا کانال اضافه لازم شد: POST صلاحیت
10. تا وقتی ادمین پروفایل را فعال نکرده و گیت‌ها کامل نشده، فروش BNPL را در پنل آماده نشان ندهید
