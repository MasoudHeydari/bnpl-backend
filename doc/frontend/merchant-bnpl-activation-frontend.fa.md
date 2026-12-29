# راهنمای اتصال پنل پذیرنده به فرایند فعال‌سازی BNPL (V1)

- مخاطب: تیم Frontend پنل Merchant
- شاخه: `feat/person-shared-credit-v1-20261124`
- مبنای بررسی کد: [`d8c15da9`](https://github.com/parstis/bnpl-backend/commit/d8c15da9e6e6ad57b80ca2b01c7f721eb79a96cd)، ۲۹ دسامبر ۲۰۲۶
- مرجع قرارداد: Router، handler، DTO، UseCase، wiring، مدل و تست‌های همین نسخه؛ این سند طرح API جدید نیست.
- دامنه: فعال‌سازی فروش اقساطی برای پذیرندهٔ حقیقی که ثبت‌نام پایهٔ Merchant Service را تکمیل کرده و در زمان ثبت درخواست اولیه شعبهٔ فیزیکی ندارد. این سند جایگزین راهنمای قبلی همین مسیر Point است، نه مسیر Participation مبتنی بر Outlet.
- وضعیت انتشار: **پیش‌انتشار؛ بخش عمدهٔ APIهای Wizard در snapshot فعلی فقط در Build توسعه mount می‌شوند.** هدف تأییدشدهٔ محصول، یکسان‌بودن APIهای تجاری در Dev/Prod است. این هدف را با موجودبودن امروز API اشتباه نگیرید. بخش ۱۰ موانع باقیمانده را روشن می‌کند.

## ۱. مرز محصول و مفاهیم

پذیرنده قبلاً ثبت‌نام کرده است. فرانت در Wizard BNPL نباید اطلاعات هویتی، محل کسب، لوگو، شماره شبا/کارت، اطلاعات بانکی یا مجوزهای ثبت‌نام پایه را دوباره از او بخواهد. ورود به این مسیر مستلزم وب‌سایت نیست؛ کانال شبکهٔ اجتماعی معتبر و ثبت‌شده کافی است. در این نسخه شعبه یا Outlet ساختگی نسازید، QR/POS، درگاه یکپارچه و احراز مستقل اینماد/مالکیت شبکهٔ اجتماعی را به فرم اجباری تبدیل نکنید.

| مفهوم | معنی و مرجع |
| --- | --- |
| Merchant / `external_merchant_id` | پذیرندهٔ ثبت‌شده؛ Merchant Service مرجع اطلاعات پایه و کانال‌های فروش، Gateway مرجع Workspace مجاز |
| `merchant_profile.id` | شناسهٔ محلی پروفایل BNPL؛ با شناسهٔ خارجی Merchant یکی نیست |
| Sales Channel / `sales_channel_id` | شناسهٔ پایدار و opaque کانال واقعی (وب‌سایت یا شبکهٔ اجتماعی)، متعلق به Merchant Service؛ لزوماً UUID نیست |
| Acceptance Point / `point_id` | شناسهٔ UUID نقطهٔ پذیرش مستقل در BNPL برای کانال و مقصد ثبت‌شده؛ با شناسهٔ کانال یا Outlet یکی نیست |
| Purchase Channel | نوع ابزار خرید در BNPL؛ در این مسیر `payment_link`؛ با Sales Channel خارجی یکی نیست |
| Master Agreement | قرارداد اصلی در سطح پذیرنده؛ یک قرارداد مؤثر معتبر می‌تواند برای درخواست‌های بعدی استفاده شود |
| Point Annex | پیوست مستقل شرایط تجاری Point و طرح/نسخه و approval revision مشخص؛ سند واقعی PDF |
| Financing Plan / `plan_version_id` | طرح اعتباری و نسخهٔ دقیق اعطاشده؛ با انتخاب نوع ابزار پذیرش فرق دارد |
| Financial Core (FC) | مرجع حقیقت مالی و مقصد تسویه؛ صرف صدور لینک یا وجود قرارداد، مجوز مالی نیست |

همهٔ مبالغ مالی باید از Backend و در واحد/ارز اعلام‌شده خوانده شوند. مقدار کمیسیون، سقف خرید، تعداد اقساط و زمان‌بندی تسویه را در UI ثابت یا محاسبهٔ تجاری نکنید. اگر کانال جدید لازم است، ثبت/ویرایش آن را در پنل Merchant انجام دهید و سپس دادهٔ مرجع را تازه کنید. کانال جایگزین با شناسهٔ جدید را مانند ویرایش ضمنی Point قبلی تلقی نکنید.

### قابلیت‌ها در نسخهٔ بررسی‌شده

| قابلیت | واقعیت در کد |
| --- | --- |
| بازکردن Draft، انتخاب کانال، Seal و بازیابی Status | REST موجود (Dev) |
| چند درخواست مستقل | هر Draft دقیقاً یک کانال؛ چند Draft بسته‌شده و حداکثر یک Draft باز در هر Merchant؛ `start_new=true` و `draft_id` قابل استفاده |
| تولید PDF مستند Master و Annex | موتور واقعی Gotenberg/ذخیرهٔ خصوصی؛ صدور دستی مجاز ادمین موجود؛ orchestration خودکار در Core/Bootstrap موجود ولی در این snapshot بدون HTTP entry point |
| تأیید رضایت به سند Master/Annex | REST موجود (Dev)، نه تأیید/فعال‌سازی خودکار خود سند |
| صلاحیت Point و طرح | اعطای دقیق صلاحیت توسط ادمین موجود؛ انتخاب یا درخواست چند طرح توسط پذیرنده در Wizard هنوز قرارداد REST ندارد |
| فعال‌سازی Point | فرمان REST مستقل (Dev)، بررسی جاری حقوقی/تجاری و FC؛ بدون ایجاد خرید |
| انتشار و مدیریت لینک Point | همان APIهای Merchant Payment Link؛ مسیر صدور Point هنوز به wiring/gate توسعه وابسته است |
| تعلیق، بازگشت به readiness و خاتمهٔ Point | منطق و آزمون داخلی موجود؛ REST lifecycle هنوز mount نشده |
| خرید خریدار | مسیر مستقل، نه مرحلهٔ Wizard؛ آمادگی لحظه‌ای باید از پاسخ معتبر خوانده شود |
| قطعیت عملیاتی | آزمون محیط واقعی Merchant/Gateway/FC/Gotenberg لازم است؛ تست Fake جای تأیید محیط واقعی نیست |

## ۲. تجربهٔ کاربری پیشنهادی (۵ مرحلهٔ نمایشی)

این پنج مرحله برای UX هستند؛ مقدار `current_stage` سرور را با نام مرحله‌های بصری یکی فرض نکنید. Widget وضعیت، دکمه‌ها و وضعیت انتظار باید از `next_actions`، `blockers`، مجوز session و فیلدهای readiness تغذیه شوند.

| مرحلهٔ نمایشی | رفتار واقعی |
| --- | --- |
| ۱. انتخاب کانال فروش | خواندن status، open/resume Draft، انتخاب یک کانال ثبت‌شده، تأیید ارسال و Seal |
| ۲. طرح و ابزار پذیرش | نمایش ابزار پشتیبانی‌شدهٔ `payment_link` و طرح‌های موجود در `eligibility`؛ تا زمان صدور Annex عدد قطعی تجاری نشان ندهید. انتخاب آزاد چند طرح در نسخهٔ کد مبنا wire contract ندارد؛ فرانت آن را جعل نکند. |
| ۳. قرارداد اصلی | فقط اگر قرارداد معتبر پذیرفته/مؤثر نیست، نمایش PDF واقعی و رضایت صریح؛ صدور و مؤثرشدن در بک‌اند |
| ۴. پیوست تجاری | PDF مستقل Point/طرح؛ شرایط دقیق قابل نمایش پس از صدور و پذیرش مستقل |
| ۵. فعال‌سازی و ابزار فروش | پس از readiness، فعال‌سازی همان Point و سپس انتشار صریح اولین Payment Link؛ نمایش جداگانهٔ تکمیل تاریخی و آمادگی فروش جاری |

**ترتیب فنی فعلی:** بک‌اند Master را قبل از binding Point و اعطای صلاحیت و Annex پیش می‌برد. مرحلهٔ دوم بصری یک نمایش/انتخاب مقدماتی است، نه API انتخاب طرح قبل از Master. اگر هنوز eligibility در پاسخ نیست، آن بخش را به زمان موجودشدن صلاحیت منتقل کنید. پنج مرحله نباید کاربر را در یک ترتیب ثابت و ناسازگار با سرور حبس کنند.

### مسیر اجرایی (بدون فراخوانی API ادمین از مرورگر)

```mermaid
flowchart TD
    A["GET status"] --> B{"draft موجود؟"}
    B -->|نه| C["POST onboarding-draft"]
    B -->|بله| D["resume exact draft_id"]
    C --> D
    D --> E["PUT channel; POST seal"]
    E --> F["GET status; پیشبرد سمت سرور"]
    F --> G{"Master مؤثر؟"}
    G -->|منتظر رضایت| H["GET PDF; پذیرش Master"]
    H --> F
    G -->|بله| I["Point و eligibility؛ مراحل بک‌اند"]
    I --> J{"Annex مؤثر؟"}
    J -->|منتظر رضایت| K["GET PDF; پذیرش Annex"]
    K --> F
    J -->|بله| L["activate_point در صورت اعلام سرور"]
    L --> M["GET status; issue_payment_link در صورت مجاز بودن"]
    M --> N["POST payment/links"]
    N --> O["GET status; مدیریت لینک و readiness"]
    F -->|مانع یا بازبینی| P["انتظار / تلاش مجدد مجاز / پیگیری"]
```

نمایش انتظار در نمودار تضمین پیشرفت خودکار نیست: در کد مبنا GET وضعیت read/projection است، Seal صرفاً پروفایل را تأمین می‌کند و پیشبرد داخلی هنوز HTTP عمومی متصل ندارد. برای تست توسعه، اپراتور مجاز یا harness بک‌اند مراحل مستقل را پیش می‌برد؛ UI فقط GET می‌کند و رضایت واقعی/فرمان مجاز کاربر را می‌فرستد. پس از انتشار orchestration، دستور HTTP و پاسخ واقعی باید به همین سند افزوده شوند.

## ۳. قرارداد HTTP مشترک

Base URL از تنظیمات محیط و Gateway تأمین شود؛ همهٔ مسیرهای این سند عمومی و تحت `/api/v1` هستند. نام سرویس در URL اضافه نکنید. مسیر عمومی خریدار را با صفحهٔ مرورگر UI یکی فرض نکنید.

### هدرها

| هدر مرورگر | استفاده |
| --- | --- |
| `Authorization: Bearer <JWT>` | همهٔ APIهای پنل Merchant؛ JWT معتبر از Identity |
| `Accept: application/json` | تمام پاسخ‌های JSON |
| `Content-Type: application/json` | درخواست با JSON body |
| `Accept: application/pdf` | دریافت بایت PDF (خطا همچنان JSON است) |
| `Accept-Language: fa-IR` یا `en-US` | پیام‌های انسانی محلی؛ status/code/enum عوض نمی‌شوند |
| `Idempotency-Key: <UUID>` | یک کلید مستقل برای هر فرمان منطقی تغییر‌دهنده؛ کلید canonical UUID برای همهٔ فرمان‌های کلیددار توصیه می‌شود |
| `X-Request-Id`، `X-Trace-Id`، `X-Correlation-Id` | اختیاری؛ برای پیگیری خطا/پاسخ |

هدرهای مورد اعتماد سمت Gateway که فرانت **نباید خودش بسازد**: `x-auth-subject-id`، `x-auth-tenant-id`، `x-auth-context-id`، `x-auth-permissions`، `x-auth-merchant-id`، `x-auth-outlet-scope` و `x-auth-outlet-ids`. Workspace این مسیر باید `ALL_OUTLETS` با لیست Outlet خالی باشد؛ این معنی «داشتن شعبه» ندارد، بلکه دسترسی گسترده به Merchant است. هیچ‌گاه merchant ID موجود در Local Storage به عنوان اختیار قابل اعتماد ارسال نشود.

### Permissions

| نام کوتاه در جدول APIها | رشتهٔ دقیق |
| --- | --- |
| P-READ | `bnpl:merchant:participations:read:merchant` |
| P-SUBMIT | `bnpl:merchant:participations:submit:merchant` |
| A-READ | `bnpl:agreements:read:merchant` |
| A-ACCEPT | `bnpl:agreements:accept:merchant` |
| L-READ | `bnpl:merchantpaymentlinks:read:merchant` |
| L-MANAGE | `bnpl:merchantpaymentlinks:manage:merchant` |

فرانت حتی در محیط توسعه باید خطای دسترسی را مدیریت کند. وضعیت `next_actions` به‌تنهایی جای Permission نیست (مثلاً مشاهدهٔ سند با پذیرش سند صلاحیت متفاوت دارد). هیچ فراخوانی Merchant نباید با permission ادمین انجام شود.

### Envelope و خطا

نمونهٔ پاسخ کامل موفق (داده و شناسه‌ها نمونه‌اند، نه دادهٔ عملیاتی):

```json
{
  "data": {
    "id": "11111111-1111-4111-8111-111111111111",
    "revision": 1,
    "sealed": false
  },
  "meta": {
    "status": "success",
    "code": "MERCHANT_ONBOARDING_DRAFT_RETURNED",
    "message": "Onboarding draft returned.",
    "status_code": 200,
    "timestamp": "2026-12-29T08:00:00Z",
    "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
    "request_id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
  }
}
```

`meta.correlation_id` و `meta.pagination` در صورت وجود اضافه می‌شوند. پیام نمونه ترجمه/متن تضمین‌شده نیست. سایر نمونه‌های این سند، مگر خلافش ذکر شود، فقط محتویات `data` هستند. GET فایل PDF استثنای envelope است.

```json
{
  "code": "VALIDATION_FAILED",
  "message": "Request validation failed.",
  "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
  "details": {
    "fields": ["sales_channel_id"],
    "violations": [
      {"code": "REQUIRED", "message": "Required.", "fields": ["sales_channel_id"]}
    ]
  }
}
```

`details` و `retry_after_seconds` درون details اختیاری‌اند. کد عمومی خطا با `blockers[].code` در status موفق متفاوت است. متن ترجمه‌شده را parse نکنید.

| HTTP | رفتار Frontend |
| --- | --- |
| 200 / 201 | نتیجهٔ فرمان را بپذیرید؛ سپس وضعیت دقیق draft را از سرور تازه کنید. |
| 400 / 422 | خطای ورودی یا پیش‌شرط؛ فیلد/کد را نمایش بدهید و بی‌جهت retry نکنید. |
| 401 | session معتبر نیست یا احراز هویت/هدر trusted ناقص است؛ به مسیر احراز هویت مراجعه کنید. |
| 403 | permission، Workspace یا اختیار پذیرش ناکافی؛ خودکار retry نکنید. |
| 404 | منبع ناموجود/خارج از دامنه یا route در build فعلی mount نشده؛ به مسیر legacy fallback نکنید. |
| 409 | تعارض revision، پیش‌شرط، سند تغییرکرده، عملیات در جریان یا idempotency؛ ابتدا GET دقیق و سپس تصمیم. |
| 429 / 503، timeout یا 5xx | احتمال اختلال یا نتیجهٔ نامعلوم؛ backoff محدود، GET وضعیت، فقط در صورت نیاز همان فرمان با همان key و payload. خطا را شکست قطعی عملیات فرض نکنید. |

الگوی کلیدها: هنگام کلیک معتبر یک UUID بسازید، کلید و intent همان فرمان unresolved را برای retry منطقی نگه دارید، دکمه را در حین درخواست غیرفعال کنید. اگر پاسخ از دست رفت کلید جدید نسازید. پس از دریافت وضعیت و تصمیم جدید کاربر (مثلاً انتخاب کانال دیگر)، کلید جدید بسازید. کلید و intent در cache scoped به Merchant/session/draft و بدون ذخیرهٔ اطلاعات حساس نگهداری شود. هنگام خروج یا تغییر Workspace دادهٔ merchant قبلی نمایش داده نشود.

## ۴. فهرست APIهای مورد نیاز پنل

همهٔ مسیرها با Prefix مشترک `/api/v1` هستند. در جدول، مسیر پس از Prefix آمده است. گروه Dev به معنی وضعیت snapshot است، نه قاعدهٔ قابل حفظ در محصول. دستورات Point و قراردادها Workspace سراسری لازم دارند.

| Method | Path | Permission | Key | موفقیت | وضعیت |
| --- | --- | --- | --- | --- | --- |
| GET | `/merchant/onboarding/status?draft_id={draft_id}` | P-READ | خیر | 200 | Dev |
| POST | `/merchant/onboarding-draft?start_new=true` | P-SUBMIT | بله | 200 | Dev |
| GET | `/merchant/onboarding-draft?draft_id={draft_id}` | P-SUBMIT | خیر | 200 | Dev |
| PUT | `/merchant/onboarding-draft/channel` | P-SUBMIT | بله | 200 | Dev |
| POST | `/merchant/onboarding-draft/seal` | P-SUBMIT | بله | 200 | Dev |
| GET | `/merchant/master-agreements` | A-READ | خیر | 200 | Dev |
| GET | `/merchant/agreements` | A-READ | خیر | 200 | هر دو با wiring |
| GET | `/merchant/agreements/{id}` | A-READ | خیر | 200 | هر دو با wiring |
| GET | `/merchant/agreements/{id}/document` | A-READ | خیر | 200 PDF | هر دو با wiring |
| POST | `/merchant/master-agreements/{id}/accept` | A-ACCEPT | بله | 200 | Dev |
| POST | `/merchant/point-annexes/{id}/accept` | A-ACCEPT | بله | 200 | Dev |
| POST | `/merchant/onboarding/points/{point_id}/activate` | P-SUBMIT | بله | 200 | Dev |
| POST | `/merchant/payment/links` | L-MANAGE | بله | 201 / replay 200 | Route مشترک، Point تحت gate توسعه |
| GET | `/merchant/payment/links?point_id={point_id}` | L-READ | خیر | 200 | مشترک |
| GET | `/merchant/payment/links/{id}` | L-READ | خیر | 200 | مشترک |
| POST | `/merchant/payment/links/{id}/rotate` | L-MANAGE | بله | 201 / replay 200 | مشترک؛ تابع پیش‌شرط Point |
| POST | `/merchant/payment/links/{id}/revoke` | L-MANAGE | خیر | 200 | مشترک |
| GET | `/merchant/payment/links/{id}/history` | L-READ | خیر | 200 | مشترک |

در queryهای GET مقدار `draft_id` و `point_id`، و در POST open مقدار `start_new` اختیاری‌اند. برای شروع اول query نداده و برای کانال بعدی به صورت صریح `start_new=true` بدهید.

## ۵. Status و بازیابی Wizard

### GET /api/v1/merchant/onboarding/status

- بدون body و Key؛ `draft_id` اختیاری و UUID.
- وقتی شناسه داده نشده باشد: پیش‌نویس باز در اولویت، در غیر این صورت آخرین draft. با شناسه: همان درخواست متعلق به همین Merchant، وگرنه 404. به محض انتخاب Draft شناسه را برای refresh و resume در مسیر صفحه نگه دارید.
- GET به خودی خود تولید PDF، اعطای eligibility، فعال‌سازی یا صدور لینک انجام نمی‌دهد. می‌تواند شواهد تجاری/حقوقی و مقصد تسویهٔ Point منتخب را مشاهده/تازه کند. این مشاهده هیچ تضمین رزرو یا مجوز مالی نیست.
- کد موفق: `MERCHANT_ONBOARDING_STATUS_RETURNED`. پاسخ با `Cache-Control: private, no-store`.

نمونهٔ **کامل data** برای پذیرنده تازه (با مجوزهای لازم و بدون Draft):

```json
{
  "onboarding_complete": false,
  "current_stage": "open_draft",
  "completed_stages": [],
  "draft": null,
  "merchant_profile": null,
  "master_agreement": null,
  "acceptance_points": [],
  "readiness": {
    "commercial_terms": "unconfirmed",
    "publication_commercial": "unknown",
    "settlement_readiness": "unknown",
    "operational_ready": false
  },
  "blockers": [{"code": "ONBOARDING_DRAFT_REQUIRED"}],
  "next_actions": ["open_draft"],
  "agreement_documents_access": "available",
  "can_issue_payment_link": false,
  "can_issue_preview_payment_link": false,
  "purchase_available": false,
  "new_commitment_allowed": false
}
```

مدل‌های DTO اصلی برای استفاده در Frontend (UUID و تاریخ به شکل string؛ فیلدهای `?` اختیاری؛ آرایهٔ خالی را تحمل کنید):

```ts
type Draft = {
  id: string;
  revision: number;
  sales_channel_id?: string;
  sealed: boolean;
};

type WizardAgreement = {
  id: string;
  status: string;
  template_id: string;
  template_version: number;
  document_sha256?: string;
  acknowledged: boolean;
  effective: boolean;
  master_id?: string;
  plan_version_id?: string;
  approval_revision?: number;
};

type WizardEligibility = {
  plan_id: string;
  plan_version_id: string;
  plan_code: string;
  status: string;
  revision: number;
  current: boolean;
};

type WizardPoint = {
  id: string;
  sales_channel_id: string;
  status: string;
  lifecycle_revision: number;
  selected: boolean;
  eligibility: WizardEligibility[];
  annexes: WizardAgreement[];
  ever_activated: boolean;
  onboarding_complete: boolean;
  payment_links: {
    prepared_count: number;
    published_count: number;
    usable_published_count: number;
  };
};

type WizardStatus = {
  application_review?: {
    revision: number;
    stage: string;
    status: "retryable" | "review_required" | "retry_approved" | "rejected" | "resolved";
    reason_code: string;
  };
  onboarding_complete: boolean;
  current_stage: string;
  completed_stages: string[];
  draft: Draft | null;
  merchant_profile: { id: string; status: string; commercial_status: string } | null;
  master_agreement: WizardAgreement | null;
  acceptance_points: WizardPoint[];
  readiness: {
    commercial_terms: "unconfirmed" | "snapshot_available";
    publication_commercial: "unknown" | "ready" | "blocked";
    settlement_readiness: "unknown" | "ready" | "not_configured" | "not_ready" | "destination_changed";
    settlement_observed_at?: string;
    operational_ready: boolean;
  };
  blockers: { code: string }[];
  next_actions: string[];
  agreement_documents_access: "available" | "restricted";
  can_issue_payment_link: boolean;
  can_issue_preview_payment_link: boolean;
  purchase_available: boolean;
  new_commitment_allowed: boolean;
};
```

شناسه‌های Point از `acceptance_points[].id` خوانده می‌شوند؛ تنها Point با `selected=true` مربوط به درخواست انتخاب‌شده است. یک Point دیگر را با index آرایه فعال نکنید. `master_agreement` و `annexes` فقط سند صادرشده و قابل نمایش را در اختیار کاربر مجاز می‌گذارند؛ با نبود مجوز خواندن، Master null و Annexes خالی می‌شود و `agreement_documents_access=restricted`.

### Stage و actionهای واقعی

| `current_stage` | action فعلی (در صورت مجاز بودن در `next_actions`) | نمایش / رفتار |
| --- | --- | --- |
| `open_draft` | `open_draft` | شروع فعال‌سازی |
| `select_sales_channel` | `select_sales_channel` | انتخاب کانال ثبت‌شده |
| `seal_draft` | `seal_draft` | تأیید و ارسال |
| `profile_pending` | — | انتظار ایجاد پروفایل |
| `merchant_profile_blocked` | — | پذیرنده فعلاً واجد شرایط ادامه نیست؛ پیگیری |
| `master_issuance_pending` | — | آماده‌سازی PDF قرارداد اصلی |
| `master_acceptance` | `review_master_for_acceptance` | دریافت PDF Master؛ پذیرش فقط پس از رضایت صریح |
| `master_activation_pending` | — | انتظار مؤثرشدن قرارداد اصلی |
| `acceptance_point_pending` | — | آماده‌سازی Point در بک‌اند |
| `acceptance_point_blocked` | — | Point در وضعیت مجاز ادامه نیست |
| `eligibility_pending` | — | انتظار اعطای صلاحیت دقیق طرح و کانال |
| `annex_issuance_pending` | — | آماده‌سازی پیوست تجاری |
| `annex_acceptance` | `review_annex_for_acceptance` | PDF پیوست دقیق، تأیید مستقل |
| `annex_activation_pending` | — | انتظار مؤثرشدن پیوست |
| `point_activation_pending` | `activate_point` | با revision فعلی فعال کنید؛ FC ممکن است آماده نباشد |
| `payment_link_pending` | `issue_payment_link` در صورت فراهم بودن publication | صدور اولین لینک |
| `onboarding_complete` | `issue_payment_link` در صورت نیاز و مجاز بودن | تکمیل تاریخی؛ مدیریت ابزار و readiness فعلی |

`completed_stages`: مقادیر موجود در کد عبارت‌اند از `draft_opened`، `sales_channel_selected`، `draft_sealed`، `profile_created`، `master_issued`، `master_acknowledged`، `master_effective`، `acceptance_point_bound`، `financing_eligibility_approved`، `annex_issued`، `annex_acknowledged`، `annex_effective`، `point_activated`، `payment_link_published`. این لیست را به مدل اجباری frontend تبدیل نکنید؛ stage/action ناشناخته باید به نمایش وضعیت و refresh امن منجر شود، نه ارسال command ناشناخته.

### Blockerها و انتظار

| کد یا گروه کد | متن/اقدام پیشنهادی UI |
| --- | --- |
| `ONBOARDING_DRAFT_REQUIRED`، `SALES_CHANNEL_SELECTION_REQUIRED`، `ONBOARDING_DRAFT_NOT_SEALED` | تکمیل فرم با action واقعی |
| `MERCHANT_PROFILE_REQUIRED`، `MERCHANT_PARTICIPATION_UNAVAILABLE` | در حال آماده‌سازی یا امکان ادامه فراهم نیست |
| `MASTER_AGREEMENT_ISSUANCE_REQUIRED`، `COMMERCIAL_ANNEX_ISSUANCE_REQUIRED` | در حال آماده‌سازی سند |
| `MASTER_AGREEMENT_ACCEPTANCE_REQUIRED`، `COMMERCIAL_ANNEX_ACCEPTANCE_REQUIRED` | مشاهده و پذیرش سند |
| `MASTER_AGREEMENT_EFFECTIVE_REQUIRED`، `COMMERCIAL_ANNEX_EFFECTIVE_REQUIRED` | در انتظار مؤثرشدن سند |
| `ACCEPTANCE_POINT_REQUIRED`، `POINT_FINANCING_ELIGIBILITY_REQUIRED` | در انتظار ایجاد Point / بررسی طرح |
| `ACCEPTANCE_POINT_LOCAL_PARTICIPATION_DENIED`، `MERCHANT_COMMERCIAL_STATUS_NOT_ACTIVE` | Point یا پذیرنده شرایط ادامه ندارد؛ پیگیری |
| `POINT_SETTLEMENT_READINESS_UNCONFIRMED`، `POINT_SETTLEMENT_NOT_READY`، `POINT_SETTLEMENT_PROVIDER_NOT_CONFIGURED`، `POINT_SETTLEMENT_DESTINATION_CHANGED` | آمادگی تسویه هنوز تأیید نشده؛ اطلاعات بانکی را در BNPL دوباره نگیرید |
| `SALES_CHANNEL_REFERENCE_UNCONFIRMED`، `POINT_TERMS_NOT_COVERED`، `POINT_PUBLICATION_READINESS_UNCONFIRMED` | شواهد کانال/تجاری آماده نیست؛ امکان انتشار قطعی نیست |
| `AGREEMENT_READ_PERMISSION_REQUIRED`، `POINT_ACTIVATION_PERMISSION_REQUIRED`، `PAYMENT_LINK_MANAGE_PERMISSION_REQUIRED` | نقش مجاز لازم است |
| `POINT_PAYMENT_LINK_REQUIRED` | در صورت action مجاز، لینک بسازید |
| `ONBOARDING_APPLICATION_REVIEW_REQUIRED`، `ONBOARDING_APPLICATION_REJECTED` | ادامه خودکار متوقف؛ درخواست نیازمند بررسی یا رد شده |

در `application_review` فقط revision، stage، status و reason_code مشتری‌پسند ارائه می‌شود (نه یادداشت/هویت اپراتور). `review_required` و `rejected` مسدودکننده‌اند؛ `retryable` اختلال قابل تلاش مجدد است و `retry_approved` اجازهٔ بازآزمایی پیش‌شرط‌ها، نه تصویب تجاری؛ `resolved` یعنی مورد بررسی رفع شده است. در کد مبنا command HTTP بررسی/advance موجود نیست؛ این status فقط برای نمایش است. `POINT_PLAN_SELECTION_REQUIRED` در نتیجهٔ **داخلی advance** برای چند grant قابل انتخاب تولید می‌شود و فعلاً GET عادی آن را تضمین نمی‌کند.

پیشنهاد UX: پس از هر فرمان، GET؛ در انتظار با backoff محدود و فقط هنگام فعال‌بودن صفحه poll وضعیت (مثلاً ۳ تا ۱۵ ثانیه، سپس دکمهٔ «بررسی مجدد»؛ این عدد توصیهٔ UI است، نه SLA). در حالت نیازمند رضایت یا رد، polling تهاجمی نکنید. تغییر Workspace/صفحه باید poll قبلی را لغو کند.

### جداسازی موفقیت تاریخی از آمادگی فعلی

- `onboarding_complete`: Point منتخب سابقهٔ فعال‌سازی و انتشار لینک دارد، نه کل Merchant؛ حتی پس از ابطال/انقضای لینک یا قطعی موقت سرویس ممکن است true بماند.
- `ever_activated`: سابقهٔ Point؛ Status جاری جداست. وضعیت Point شامل `pending_readiness`، `active`، `suspended`، `terminated` است.
- `payment_links`: شمار ریشه‌های منطقی؛ نسخه‌های rotate دوباره شمرده نمی‌شوند. لینک داخلی آماده‌شده انتشار واقعی نیست.
- `can_issue_payment_link`: قابلیت انتشار با مجوز و شواهد تجاری/حقوقی معتبر؛ به تنهایی آمادگی خرید یا FC را ثابت نمی‌کند. `can_issue_preview_payment_link` در مسیر فعلی false است.
- `purchase_available`، `new_commitment_allowed` و `readiness.operational_ready`: مشاهدهٔ فعلی از Point منتخب، لینک قابل استفاده و مقصد تسویهٔ دقیق فعلی؛ پیش‌شرط نهایی خرید و اعتبار خریدار در Backend مجدداً ارزیابی می‌شود.
- وضعیت `not_configured` یا `unknown` یا `destination_changed` خطای مالی قطعی یا ابطال Master نیست؛ وضعیت «آماده‌سازی/پیگیری» مستقل نشان دهید.

## ۶. APIهای ثبت و ادامهٔ درخواست

### ۶.۱. بازکردن درخواست — POST /api/v1/merchant/onboarding-draft

بدون JSON body، با `Idempotency-Key`. query `start_new` از نوع bool و اختیاری.

پاسخ 200:
```json
{"id":"11111111-1111-4111-8111-111111111111","revision":1,"sealed":false}
```

- بدون `start_new=true` همان Draft قابل بازیابی برمی‌گردد (حتی sealed).
- با `start_new=true` بعد از sealed قبلی، Draft جدید باز می‌شود؛ اگر Draft قابل ویرایش از قبل وجود داشته باشد همان برمی‌گردد. برای اضافه‌کردن کانال دوم از این query استفاده کنید، نه تغییر Draft sealed قبلی.
- هر request یک کانال؛ برای انتخاب چند کانال در UX، یک درخواست مستقل برای هر کانال بعد از Seal قبلی ایجاد کنید. ساخت چند Draft باز موازی مجاز نیست.
- با GET `/api/v1/merchant/onboarding-draft?draft_id={id}` همان DTO خوانده می‌شود؛ explicit شناسهٔ بیگانه/ناموجود 404.

### ۶.۲. ثبت کانال — PUT /api/v1/merchant/onboarding-draft/channel

```json
{"draft_id":"11111111-1111-4111-8111-111111111111","expected_revision":1,"sales_channel_id":"social-channel-123"}
```

پاسخ 200:
```json
{"id":"11111111-1111-4111-8111-111111111111","revision":2,"sales_channel_id":"social-channel-123","sealed":false}
```

کانال را از اطلاعات Merchant Service انتخاب کنید. در BNPL REST فعلی endpoint فهرست Sales Channel متعلق به پذیرنده منتشر نشده؛ gRPC `ListSalesChannels` / `GetSalesChannel` بین‌سرویسی‌اند. از ID دریافتی Merchant panel استفاده کنید و قرارداد لیست خارجی را از تیم مالک بگیرید؛ endpoint فرضی مثل `/merchant/sales-channels` نسازید. آدرس سایت، handle، platform، نوع یا وضعیت را به این بدنه اضافه نکنید. Backend تعلق، فعالیت و نسخهٔ مشاهده‌شده را اعتبارسنجی می‌کند.

### ۶.۳. Seal — POST /api/v1/merchant/onboarding-draft/seal

```json
{"draft_id":"11111111-1111-4111-8111-111111111111","expected_revision":2}
```

پاسخ 200:
```json
{"id":"11111111-1111-4111-8111-111111111111","revision":2,"sales_channel_id":"social-channel-123","sealed":true}
```

مقدار revision را از پاسخ واقعی بگیرید، افزایش آن را حدس نزنید. Seal شواهد immutable ثبت اولیه (حقیقی، ثبت پایه کامل، وضعیت ACTIVE مرجع، بدون شعبه و کانال معتبر) را ذخیره می‌کند؛ در صورت نبود، پروفایل `pending_review` ایجاد می‌کند و پروفایل موجود را حفظ می‌کند. قرارداد، Point، صلاحیت طرح یا مجوز فروش صادر نمی‌کند. پس از Seal امکان تغییر کانال در همان Draft نیست. اگر اطلاعات مرجع تغییر کند، خطای واقعی را نمایش دهید و دوباره وضعیت/کانال را بخوانید؛ ثبت مجدد اطلاعات پایه در BNPL راه‌حل نیست.

برای درخواست جدید، کانال جدید و `start_new=true`؛ Master معتبر مشترک می‌ماند. افزودن شعبه در آینده نباید به‌خودی‌خود Point قبلاً فعال را نامعتبر کند؛ محدودیت ورود درخواست اولیهٔ بدون شعبه با اعتبار جاری Point فرق دارد.

## ۷. طرح، شرایط تجاری و قرارداد PDF

### ۷.۱. نمایش اطلاعات طرح و ابزار

در snapshot فعلی فیلدهای eligibility از Wizard شامل plan_id، plan_version_id، plan_code، status، revision و current است. فقط `current=true` و `status=approved` را grant فعلی بدانید. کاربر plan version یا commission را در بدنه‌های Draft/Seal ارسال نمی‌کند. کاتالوگ Participation قدیمی (Outlet) منبع plan grant برای Point نیست. پیشبرد داخلی اگر چند grant جاری ببیند متوقف می‌شود؛ هیچ plan را خودسرانه انتخاب نمی‌کند.

پس از صدور Annex، `GET /api/v1/merchant/agreements/{id}` با A-READ، اطلاعات دقیق سند در `data.agreement` و آرایهٔ `data.acceptances` می‌دهد. از `agreement.terms_snapshot` سند همان Point استفاده کنید؛ شکل تجاری snapshot فعلی Annex شامل `schema`، `currency`، `merchant_terms[]` است. در سطر دقیق:
- `plan_id`، `plan_version_id`، `plan_version`، `plan_code`
- `installment_count`، `initial_payment_required`، `repayment_schedule`، `purchase_channel`
- `commission_at_issue_bps`، `commission_min_bps`، `commission_max_bps`؛ واحد BPS (۱۰۰ BPS = ۱ درصد)
- `commission_policy` و `settlement_policy` با id/version
- `settlement_schedule[]` شامل `month_offset`، `day_of_month`، `share_bps`؛ زمان‌بندی نسبی قرارداد، نه تاریخ تسویهٔ یک خرید واقعی

Master، Annex و قراردادهای دیگر snapshotهای متفاوت دارند؛ این structure را به همهٔ agreement_typeها اعمال نکنید. در snapshot بررسی‌شده سقف مبلغ/مدت مستقل Point هنوز به DTO Annex افزوده نشده؛ برای UI رقم قطعی نسازید. ارز خرید Point باید از شرایط Annex معتبر گرفته شود، نه آرایه خالی ارز Merchant Profile. قرارداد نهایی PDF و backend مرجع هستند؛ نمایش خلاصهٔ تجاری جایگزین مشاهدهٔ PDF نیست.

### ۷.۲. تولید PDF در بک‌اند (Gotenberg)

در کد فرآیند واقعی:
1. انتخاب template فعال و نسخهٔ منتشرشده، رزرو سند برای scope دقیق و snapshot اطلاعات حقوقی/تجاری.
2. رندر HTML قرارداد به PDF با renderer پیکربندی‌شدهٔ Gotenberg خارج از تراکنش DB؛ بررسی کامل‌بودن بایت‌ها و محاسبه SHA-256.
3. ذخیرهٔ خصوصی immutable artifact و ثبت digest؛ در صورت بازیابی یک artifact قبلی معتبر، همان بایت‌ها استفاده می‌شوند، نه قرارداد جدید.
4. سند در `pending_acceptance` برای طرف قرارداد قابل مشاهده می‌شود. در صورت نبود سند/خطای renderer، رضایت را باز نکنید.

مسیر داخلی `EnsureOnboardingMaster` و `EnsureOnboardingAnnex` این عملیات را از orchestration انجام می‌دهند. در مبنای فعلی، entry point عمومی advance هنوز ثبت نشده و صدور دستی مجاز از مسیر ادمین زیر امکان‌پذیر است (فقط جهت شناخت رفتار بک‌اند، **پنل پذیرنده این‌ها را فراخوانی نمی‌کند**):
- `POST /api/v1/admin/agreements/merchant-master/issue`
- `POST /api/v1/admin/agreements/point-annexes` (رزرو)
- `POST /api/v1/admin/agreements/point-annexes/{id}/issue` (صدور PDF)

Generic generate/preview template مسیر جایگزین رضایت Master یا Annex Wizard نیست. Gotenberg، storage و template code نباید مستقیماً از browser تنظیم یا فراخوانی شوند.

### ۷.۳. خواندن متادیتا و PDF

- Master جاری: `status.master_agreement`؛ در صورت نیاز `GET /api/v1/merchant/master-agreements` (آرایهٔ موارد صادرشده با id، template_id، template_version، document_sha256، status و document_path).
- Annex جاری: `status.acceptance_points.find(p => p.selected).annexes`؛ سندی که master_id آن منطبق بر Master جاری و plan_version_id و approval_revision آن منطبق با grant فعلی approved/current باشد. فقط سند `pending_acceptance` با digest و `acknowledged=false` را برای پذیرش جدید ارائه کنید. اگر بیش از یک سند واجد شرایط است و scope انتخاب مشخص نیست، انتخاب دلخواه نکنید؛ نیازمند رفع ابهام بک‌اند است.
- فهرست و جزئیات عمومی سند: `GET /api/v1/merchant/agreements` (آرایه در data، فیلتر اختیاری `status`) و `GET /api/v1/merchant/agreements/{id}`؛ از وضعیت Wizard برای هدایت پذیرش استفاده کنید، نه لیست قراردادهای قدیمی.

**دریافت بایت دقیق فایل:**
```http
GET /api/v1/merchant/agreements/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa/document
Authorization: Bearer <JWT>
Accept: application/pdf
```

پاسخ موفق:
```http
HTTP/1.1 200 OK
Content-Type: application/pdf
Content-Disposition: attachment; filename="agreement-aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa.pdf"
Cache-Control: no-store
X-Content-Type-Options: nosniff
X-Document-Sha256: <64 hexadecimal characters>
```

Body بایت‌های PDF ذخیره‌شده است، نه JSON، base64، download URL یا HTML. برای مرورگر، fetch با Bearer انجام بدهید، status و نوع محتوا را بررسی کنید، blob را داخل PDF viewer یا object URL محلی نمایش دهید و URL را هنگام خروج revoke کنید. لینک عمومی یا URL دائمی storage وجود ندارد. اگر خطای JSON برگشت، آن را parse کنید، نه PDF.

Digest مورد انتظار را از متادیتا/Status همان سند بگیرید و روی بایت‌های دقیق دریافت‌شده نیز SHA-256 حساب کنید (در HTTPS/secure context با Web Crypto) و تطبیق دهید. در mismatch پذیرش را مسدود و status/PDF جاری را مجدداً بگیرید. هدر `X-Document-Sha256` اگر در same-origin/پیکربندی مجاز CORS قابل خواندن است نیز باید تطبیق داشته باشد. در Envoy هر دو محیط در snapshot فعلی این هدر و Content-Disposition در `expose_headers` نیستند؛ در cross-origin به readable بودن آن‌ها تکیه نکنید. نام فایل محلی را از ID و digest را از DTO بگیرید؛ اگر محاسبهٔ digest ممکن نیست، پذیرش بدون تأیید را به fallback ناامن تبدیل نکنید و با تیم زیرساخت هماهنگ کنید.

نمونهٔ منطق پیشنهادی viewer (نه API جدید):
```ts
async function getReviewedPdf(base: string, token: string, doc: WizardAgreement) {
  if (!doc.document_sha256) throw new Error("Missing document digest");
  const res = await fetch(
    base + "/api/v1/merchant/agreements/" + encodeURIComponent(doc.id) + "/document",
    { headers: { Authorization: "Bearer " + token, Accept: "application/pdf" },
      cache: "no-store" }
  );
  if (!res.ok) throw await res.json().catch(() => new Error("Document unavailable"));
  if (!res.headers.get("content-type")?.startsWith("application/pdf"))
    throw new Error("Unexpected content type");
  const bytes = await res.arrayBuffer();
  const sha = Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256", bytes)),
    b => b.toString(16).padStart(2, "0")).join("");
  const header = res.headers.get("X-Document-Sha256");
  if (sha !== doc.document_sha256 || (header && header !== sha))
    throw new Error("Document changed");
  return { blob: new Blob([bytes], {type: "application/pdf"}), sha };
}
```

اطلاعات قرارداد، بایت PDF و digest به همراه اطلاعات هویتی را analytics/log یا cache سراسری نفرستید. نمایش snapshot برای مطالعهٔ کاربر است؛ قبلاً دیدن سند دیگری یا کلیک «ادامه» رضایت به سند فعلی محسوب نمی‌شود.

### ۷.۴. پذیرش سند با رضایت صریح

برای Master: `POST /api/v1/merchant/master-agreements/{id}/accept`

برای Annex: `POST /api/v1/merchant/point-annexes/{id}/accept`

هر دو A-ACCEPT، Workspace سراسری و `Idempotency-Key` لازم دارند. بدنه دقیق و مشترک:

```json
{
  "accepted": true,
  "template_id": "33333333-3333-4333-8333-333333333333",
  "template_version": 1,
  "document_sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
}
```

مقادیر بالا نمونه‌اند؛ ID/نسخه/digest واقعی باید دقیقاً از سند بررسی‌شده بیایند. `accepted: true` فقط در اثر اقدام صریح کاربر پس از نمایش موفق سند؛ پیش‌فرض checkbox false. سمت سرور اختیار شخص حقیقی طرف قرارداد و تطبیق سند بررسی می‌شود؛ A-ACCEPT به‌تنهایی اثبات signer بودن نیست. Generic `/merchant/agreements/{id}/accept` را برای این دو نوع جایگزین نکنید.

پاسخ 200، `meta.code=AGREEMENT_ACCEPTED`:
```json
{
  "command_id":"55555555-5555-4555-8555-555555555555",
  "agreement_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
  "template_id":"33333333-3333-4333-8333-333333333333",
  "template_version":1,
  "document_sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "acknowledged_at":"2026-12-29T08:30:00Z"
}
```

این رسیدِ acknowledgment است؛ توافق‌نامه الزاماً هنوز active/effective نیست. همان فرمان idempotent است. پس از موفقیت GET status را با draft_id تکرار کنید. در صورت رد یا انصراف، POST نزنید؛ مسیر decline جداگانه در این API تعریف نشده است. هنگام تغییر سند، تأیید قبلی UI را پاک و PDF جدید را ارائه کنید.

## ۸. فعال‌سازی Point و صدور لینک

### فعال‌سازی — POST /api/v1/merchant/onboarding/points/{point_id}/activate

فقط وقتی `next_actions` شامل `activate_point` و Point منتخب درست است و P-SUBMIT دارید. Key و body:

```json
{"expected_revision":0}
```

`expected_revision` همان `acceptance_points[].lifecycle_revision` از status جاری است (صفر در شروع می‌تواند معتبر باشد؛ همیشه صفر نفرستید). پاسخ 200:
```json
{"point_id":"44444444-4444-4444-8444-444444444444","status":"active","revision":1}
```

فعال‌سازی مستقل Point، Master/Annex مؤثر، grant و policy مناسب، تعلق و پیوستگی کانال و readiness مقصد FC را دوباره بررسی می‌کند. خواندن مقصد تسویه در این مرحله ثبت Entitlement، ساخت Position، پرداخت یا برداشت نیست. پس از فرمان از GET status استفاده کنید. در اختلال FC روی `pending_readiness` بمانید و retry مجاز را دنبال کنید؛ هیچ mock مالی در frontend نسازید.

### صدور لینک — POST /api/v1/merchant/payment/links

فقط با L-MANAGE و `can_issue_payment_link=true` برای Point درست (در جریان Wizard، اولین انتشار با `issue_payment_link` در next_actions). برای ساخت لینک اضافی در صفحه مدیریت، capability جاری را دوباره بررسی کنید، حتی اگر Wizard تکمیل تاریخی باشد. Key لازم است؛ body:
```json
{"point_id":"44444444-4444-4444-8444-444444444444","expected_activation_revision":1}
```

مقدار revision آخرین lifecycle_revision فعال؛ `external_outlet_id` را نفرستید. body شامل مبلغ، ارز یا تعداد اقساط نیست؛ این لینک ابزار پذیرش است، نه مبلغ یک خرید.

نمونهٔ پاسخ 201 (تکرار همان command با `replayed=true`، 200):
```json
{
  "preview_only":false,
  "point_id":"44444444-4444-4444-8444-444444444444",
  "activation_revision":1,
  "id":"77777777-7777-4777-8777-777777777777",
  "root_link_id":"77777777-7777-4777-8777-777777777777",
  "external_merchant_id":"88888888-8888-4888-8888-888888888888",
  "purchase_channel":"payment_link",
  "version":1,
  "status":"active",
  "public_token":"mpl_example",
  "valid_from":"2026-12-29T08:40:00Z",
  "token_replayable_until":"2026-12-30T08:40:00Z",
  "replayed":false
}
```

`token_replayable_until` مهلت تحویل مجدد توکن با همان Key است، نه تاریخ انقضای لینک. تاریخ‌های بالا صرفاً نمونه هستند. کد موفق `MERCHANT_PAYMENT_LINK_CREATED`. پاسخ no-store است. توکن صرفاً در پاسخ صدور/Rotate ارائه می‌شود؛ در GETها قابل بازخوانی نیست. آن را برای کپی/اشتراک‌گذاری توسط کاربر با مسیر **صفحهٔ عمومی خریدار که فرانت مالک آن است** و تنظیمات محیط ترکیب کنید؛ مسیر API Resolve به‌خودی خود صفحهٔ پرداخت HTML نیست. URL عمومی ثابت اختراع نکنید. توکن خام را به log/analytics یا Local Storage دائمی نفرستید؛ اگر تحویل گم شد، در بازهٔ مجاز همان Key/بدنه را بازیابی، در غیر این صورت طبق چرخهٔ rotate مدیریت کنید.

بعد از صدور، status و لیست لینک را تازه کنید. `preview_only=false` تضمین آمادگی جاری فروش نیست؛ بخش ۵ را برای نمایش اعمال کنید.

## ۹. مدیریت لینک پرداخت پس از فعال‌سازی

مسیرهای موجود Outlet تغییر نکرده‌اند. نوع لینک از وضعیت ذخیره‌شدهٔ سرور خوانده می‌شود. لینک Point فقط با Workspace سراسری دیده و مدیریت می‌شود. فهرست خالی `200` با `data: []` است.

توکن خام، هش توکن و دادهٔ مالی داخلی در فهرست، مشاهده و تاریخچه برنمی‌گردد.

### فهرست

`GET /api/v1/merchant/payment/links`

- مجوز خواندن: `bnpl:merchantpaymentlinks:read:merchant`
- Query اختیاری: `point_id`
- فیلتر `point_id` فقط با Workspace سراسری مجاز است.

نمونهٔ آیتم Point:

```json
{
  "id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
  "root_link_id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
  "external_merchant_id": "8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c",
  "point_id": "44444444-4444-4444-8444-444444444444",
  "activation_revision": 1,
  "preview_only": false,
  "purchase_channel": "payment_link",
  "version": 1,
  "status": "active",
  "lifecycle_usable": true,
  "valid_from": "2026-08-09T12:00:00Z",
  "created_at": "2026-08-09T12:00:00Z",
  "updated_at": "2026-08-09T12:00:00Z"
}
```

اقدام پیشنهادی: لینک Point منتشرشده را با وضعیت چرخهٔ واقعی آن نشان دهید. `preview_only=false` نوع انتشار است و `lifecycle_usable=true` مجوز مالی خرید نیست.

### مشاهده

`GET /api/v1/merchant/payment/links/{id}`

همان شکل آیتم فهرست را مستقیماً در `data` برمی‌گرداند. دسترسی پذیرندهٔ دیگر یا لینک خارج از دامنه نباید جزئیات لینک را نشان دهد.

### ابطال

`POST /api/v1/merchant/payment/links/{id}/revoke`

- مجوز مدیریت
- بدون بدنه
- تکرار ابطال همان `root_link_id`، `revoked_ids` و `revoked_at` قبلی را برمی‌گرداند.

```json
{
  "root_link_id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
  "revoked_ids": ["7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b"],
  "revoked_at": "2026-08-09T12:00:00Z"
}
```

پس از ابطال، خرید تازه از آن لینک شروع نمی‌شود. Checkoutهای Resolveشده ولی هنوز تأییدنشده نباید به تعهد مالی جدید برسند. اگر تأیید مالی قبلاً شروع شده باشد، بازیابی همان عملیات حفظ می‌شود. تاریخچه بعد از ابطال و تعلیق Point قابل خواندن است؛ نمایش تاریخچه مجوز خرید جدید نیست.

### چرخش

`POST /api/v1/merchant/payment/links/{id}/rotate`

- مجوز مدیریت
- `Idempotency-Key` الزامی
- بدنه اختیاری: `{"grace_period_seconds": 3600}`

چرخش توکن جدید می‌سازد، به همان Point و همان `activation_revision` می‌ماند، و سیاست تجاری/حقوقی/کانال/نسخهٔ فعال را دوباره بررسی می‌کند. لینک به Point یا مقصد دیگر منتقل نمی‌شود. `preview_only` حفظ می‌شود. تکرار همان کلید تا پایان پنجرهٔ تحویل همان توکن را برمی‌گرداند.

پاسخ موفق چرخش اول معمولاً `201` است؛ بازپخش همان کلید `200` با `replayed=true`. اگر Point تعلیق شده یا revision فعال عوض شده باشد، چرخش رد می‌شود.

بدنه بدون grace_period_seconds از default پیکربندی استفاده می‌کند و مقدار بیش از MaxGrace پیکربندی رد می‌شود. کلیدهای لینک از نظر backend رشتهٔ غیرخالی با حداکثر ۱۲۸ کاراکتر هستند؛ UUID canonical توصیهٔ یکپارچهٔ فرانت است. مهلت چرخش همان سیاست مشترک لینک Outlet است. وقتی `grace_period_seconds` مثبت است، توکن قبلی تا پیش از `valid_until` در وضعیت `retiring` می‌ماند و برای Resolve و شروع Checkout معتبر قابل استفاده است. در لحظهٔ `valid_until` توکن قبلی دیگر قابل استفاده نیست. `grace_period_seconds: 0` توکن قبلی را بلافاصله از اعتبار خارج می‌کند. ابطال لینک در همین مهلت، توکن قبلی و توکن تازه را هر دو از Resolve عمومی خارج می‌کند. ادامهٔ Checkout از قبل ساخته‌شده با توکن تاریخی نشست انجام می‌شود.

### تاریخچه

`GET /api/v1/merchant/payment/links/{id}/history`

نسخه‌ها و وضعیت‌های چرخه را به‌صورت آرایه در `data` برمی‌گرداند. بعد از تعلیق Point هم برای مالک مجاز قابل خواندن است. توکن خام ندارد.

### پیوست فنی: Checkout خریدار با لینک منتشرشده

این قسمت مرز خروج از Wizard و شروع خرید است، نه فرایند پنل Merchant. Resolve اولیه عمومی است؛ ساخت و ادامهٔ Checkout خریدار به JWT و مجوزهای مربوطه نیاز دارد.

1. `GET /api/v1/payment/links/{token}` لینک منتشرشده را Resolve می‌کند. پاسخ Point دارای `preview_only: false` است و `external_outlet_id` ندارد. توکن فعال و توکن در مهلت چرخش، تا پیش از `valid_until`، هر دو Resolve می‌شوند.
2. `POST /api/v1/payment/links/{token}/checkout/sessions` با مبلغ، ارز و `Idempotency-Key` نشست می‌سازد. ساخت نشست جدید فقط با توکنی انجام می‌شود که در همان لحظه قابل استفاده باشد.
3. `GET /api/v1/payment/links/{token}/checkout/sessions/{session_token}` وضعیت، گزینه‌های اعتبار و پیشنهاد را می‌خواند.
4. `PUT /api/v1/payment/links/{token}/checkout/sessions/{session_token}/selection` طرح/نوع اعتبار را انتخاب می‌کند.
5. `POST /api/v1/payment/links/{token}/checkout/sessions/{session_token}/confirm` تأیید است.

پس از ساخت نشست، ادامه با توکن نشست هم ممکن است:

- `GET /api/v1/payment/links/checkout/sessions/{session_token}`
- `PUT /api/v1/payment/links/checkout/sessions/{session_token}/selection`
- `POST /api/v1/payment/links/checkout/sessions/{session_token}/confirm`

در GET مقدار `new_commitment_allowed` و صلاحیت پیشنهاد خریدار را برای نمایش دکمهٔ تأیید اولیه بخوانید؛ این مقادیر تضمین ثبت تعهد نیستند. تأیید دوباره همهٔ شواهد جاری و مقصد پین‌شده را بررسی می‌کند. اگر provider مشترک مالی پیکربندی نشده باشد، شروع تعهد جدید رد می‌شود. هیچ وضعیت یا نتیجهٔ مالی را از `preview_only` استنباط نکنید. `preview_only=false` صرفاً نوع انتشار است.

### پیوست فنی: شکست قطعی پیش‌پرداخت، Retry و لغو امن

اگر تأیید مالی قبلاً ثبت شده و Financial Core پیش‌پرداخت را به‌طور قطعی `failed` یا `canceled` بدون وصول اعلام کند:

- در مهلت معتبر قرارداد، Checkout به `open` برمی‌گردد و همان قرارداد `payment_pending` حفظ می‌شود. Claim مالی صاحب اعتبار باقی می‌ماند.
- اگر `retry_payment_available=true` و `next_action=retry_payment` است، با همان نشست، شناسهٔ نسل پیشنهاد و **کلید Idempotency جدید برای تلاش جدید**، Confirm کنید. مثال: `{"evaluation_generation":2}`. بازپخش همان Key و نسل تلاش جدید دیگری نمی‌سازد. Backend تلاش قبلی را از وضعیت جاری خودش تعیین می‌کند. پس از refresh همان فرمان را نگه دارید. URL فقط وقتی `payment_required=true` است قابل استفاده است.
- لینک باطل/تعلیق‌شده، مهلت گذشته یا شواهد مالی مبهم اجازهٔ Retry جدید نمی‌دهند؛ بازیابی فرمان قبلی محفوظ است.
- در صورت صرف‌نظر، `POST /api/v1/payment/links/checkout/sessions/{session_token}/cancel` یا مسیر nested متناظر را با JWT معتبر فراخوانی کنید. Backend مالکیت و همهٔ شواهد مالی را بررسی می‌کند؛ صرف timeout یا انقضای نشست مجوز لغو نیست.
- وضعیت `canceled` یا `expired` پایان مسیر است؛ `processing` یا ابهام مالی نیازمند بازخوانی/بازیابی همان عملیات است. وضعیت موفق تنها از سرور خوانده شود.

### مرز فروش شعبه‌دار

برای پذیرندهٔ دارای شعبه، گردش قبلی Participation و Payment Link مستقل است. مسیر فهرست شعبه‌ها `GET /api/v1/merchant/outlets` و شناسهٔ خارجی `outlet_id` است. در آن گردش `point_id` به جای Outlet استفاده نمی‌شود. Outlet، POS و Website نیز از قاعدهٔ مشترک Retry همان Checkout پس از شکست قطعی قابل‌تلاش و حفظ Claim مالی استفاده می‌کنند. OTP در POS و Website در صورت نیاز تازه گرفته می‌شود؛ Payment Link از احراز هویت JWT استفاده می‌کند.


## ۱۰. وابستگی‌ها و قراردادهای هنوز منتشرنشده در مبنای کد

این بخش برای جلوگیری از دوباره‌کاری تیم‌هاست؛ نام route یا DTO آینده را تعهد API تلقی نکنید. تیم Frontend می‌تواند هم‌زمان UI و اتصال قراردادهای محقق‌شده را توسعه دهد. برای progress واقعی انتها‌به‌انتها باید این موارد در نسخهٔ بعدی بک‌اند نهایی و با اجرای واقعی تست شوند.

| موضوع | مشاهده در کد مبنا و کار Frontend |
| --- | --- |
| Dev/Prod | Router/Wiring بخش Draft، Status، Master/Annex consent و Point activation را در Development ثبت می‌کنند؛ Point publication نیز gate توسعه دارد. تصمیم محصول انتشار همهٔ routeهای تجاری در هر دو Build است، اما در مبنای این سند هنوز اجرا نشده. همان نام مسیرهای واقعی را حفظ کنید؛ مسیرهای Dev فرضی یا URL دوم نسازید. |
| پیشبرد خودکار | `AdvanceMerchantOnboardingApplication` در Bootstrap و `AdvanceApplication` در Core پیاده شده‌اند ولی هیچ HTTP route پیشبرد در Router مبنا ثبت نشده. این فرمان داخلی Master/Annex واقعی را ایجاد/مؤثر، Point را bind/activate می‌کند و برای تأیید کاربر، صلاحیت حل‌نشده، انتخاب مبهم طرح، انتشار لینک یا review متوقف می‌شود. هیچ API فرضی advance را صدا نزنید. |
| چند طرح و صلاحیت خودکار | ساخت Annex خودکار تنها برای یک grant دقیق فعلی ادامه پیدا می‌کند. API انتخاب طرح مستقل Point و اعطای خودکار صلاحیت در این مبنا کامل نیست؛ UI قابلیت/شرایطی را که API برنگردانده انتخاب‌پذیر نکند. انتخاب چند طرح نیازمند grant و پیوست دقیق هر طرح و نسخه است. |
| سقف مبلغ و مدت | پیوست فعلی ارز، نسخه طرح، تعداد اقساط، کمیسیون و تسویه را دارد ولی سقف مبلغ/مدت مستقل Point هنوز قرارداد عمومی ندارد. تا نهایی‌شدن policy/Annex فیلد جدید یا رقم ثابت اضافه نکنید. |
| چرخه عمر Point | suspend/resume-to-pending/terminate در Core و DB آزمون شده، HTTP lifecycle هنوز ثبت نشده. دکمهٔ مدیریتی lifecycle فقط بعد از انتشار route/permission/body واقعی فعال شود. ابطال لینک ≠ تعلیق Point؛ resume ≠ active شدن. |
| بررسی ادمین و فهرست درخواست‌ها | application review، admin detail/list/history در Core/Bootstrap موجودند؛ route جدید عمومی در کد مبنا نیست. در پنل Merchant، `application_review` را نمایش دهید. GET با `draft_id` برای درخواست دقیق موجود است ولی API لیست همهٔ Draftهای Merchant موجود نیست. برای بازیابی پس از refresh شناسهٔ انتخاب‌شده را در مسیر/ناوبری scoped نگه دارید؛ لیست محلی را مرجع حقیقت ندانید. |
| فهرست Sales Channel | قرارداد REST لیست کانال متعلق به Merchant باید از تیم Merchant تأمین شود؛ BNPL gRPC read دارد، رابط HTTP مصرف مرورگر ندارد. |
| Gateway Workspace | Envoy محلی و Hamravesh مسیر مشترک `/api/v1/merchant` را به BNPL می‌فرستند، JWT و strip هدرهای Workspace دارند؛ کامنت و Lua فعلی نشان می‌دهند Workspace Resolver مورد اعتماد هنوز در همین snapshot پیاده نشده است. در نبود Resolver واقعی لازم است تیم زیرساخت محیط تست را با resolution مجاز آماده کند؛ frontend هدرهای اعتماد را spoof نکند. |
| PDF و CORS | Gotenberg/Template/Private storage باید آماده باشند. header digest از BNPL می‌آید اما expose در Envoy فعلی وجود ندارد؛ از digest DTO و بایت PDF استفاده کنید یا هماهنگی CORS انجام شود. |
| محیط مالی | نتیجهٔ readiness از FC و حقیقت پول از FC. Fake Simulator تنها برای Dev، جدا و loopback؛ استفاده مستقیم browser یا نتیجهٔ آزمایشی به عنوان تأیید واقعی ممنوع. Swagger API تجاری نیست و فعال‌سازی آن تابع build/config موجود است. |

برای تشخیص پیشرفت مراحل وابسته به بک‌اند، **صرف Poll کردن GET کافی نیست**. تا انتشار orchestration، سناریوی تست باید با backend harness/اپراتور مجاز پیش برود. مسیرهای ادمین که در کد فعلی وجود دارند (مستند جهت آگاهی تیم Backend، نه فراخوانی از frontend پذیرنده):
- `POST /api/v1/admin/merchant/onboarding-points/bind`
- `POST /api/v1/admin/merchant/onboarding-points/eligibility`
- `POST /api/v1/admin/agreements/merchant-master/issue`
- `POST /api/v1/admin/agreements/merchant-master/{id}/activate`
- `POST /api/v1/admin/agreements/point-annexes`
- `POST /api/v1/admin/agreements/point-annexes/{id}/issue`
- `POST /api/v1/admin/agreements/point-annexes/{id}/activate`

هنگام عرضهٔ تغییرات بعدی، این سند باید با همان commit دارای Router/DTO جدید به‌روزرسانی شود؛ UI را به data placeholder غیرقابل‌تمایز با API واقعی متصل نکنید.

## ۱۱. چک‌لیست تحویل و آزمون تیم فرانت

| سناریو | معیار پذیرش |
| --- | --- |
| ورود پذیرندهٔ تازه | GET status، نبود Draft و شروع؛ بدون فرم هویت/شبا/شعبه |
| انتخاب و Seal کانال اجتماعی یا وب‌سایت | فقط ID معتبر؛ revision جدید از سرور؛ بدون ثبت تکراری کانال |
| خروج و بازگشت | بازیابی draft_id دقیق، همان سند و stage؛ بازکردن Draft جدید بدون قصد کاربر ممنوع |
| دو تب هم‌زمان | stale revision / conflict → refresh؛ به‌صورت خام retry نکنید |
| پاسخ گم‌شده | همان command UUID و payload؛ پیام موفقیت مضاعف/فرمان دوباره ایجاد نشود |
| قرارداد Master | PDF واقعی نمایش داده شود، digest تطبیق داده شود؛ امکان تأیید پیش‌فرض وجود نداشته باشد |
| قرارداد Master از قبل مؤثر | ردکردن مرحلهٔ تکراری تأیید؛ استفاده از وضعیت سرور |
| مصوبه/Annex | شرایط دقیق طرح و Point؛ پذیرش مستقل، منع استفادهٔ سند یا digest قدیمی |
| نبود permission خواندن/پذیرش | خطای مناسب و عدم نمایش/پذیرش ناخواسته؛ عدم دسترسی به سند Merchant دیگر |
| application_review | حالت retryable / review_required / rejected / resolved به‌درستی و بدون جعل approval |
| FC قطع یا مقصد تغییر کرده | عدم نمایش فروش آماده؛ حفظ progress تاریخی و retry/reconciliation طبق Backend |
| فعال‌سازی و صدور لینک اول | revision صحیح، link منتشرشده و GET وضعیت؛ عدم ساخت URL نامعتبر |
| لینک باطل یا Rotate | نمایش نسخه‌ها و وضعیت، افشای توکن از GET ممنوع؛ حفظ سابقه و بررسی readiness |
| کانال دوم | Draft جدید؛ Master مشترک، Annex و AP مستقل؛ عملیات کانال دوم، اولی را غیرفعال نکند |
| وضعیت ناشناخته | نمایش امن/refresh؛ عدم ارسال عمل ناشناخته یا fallback به مسیر legacy |
| تست محیط واقعی | مرورگر → Gateway با JWT/Workspace واقعی → BNPL → Merchant/FC و Gotenberg؛ مجوز و CORS واقعی بررسی شود |
| خرید نخست | Resolve و Checkout به عنوان خریدار مجزا، با ارز Annex معتبر و نتیجهٔ واقعی FC؛ به صرف onboarding_complete=true موفق فرض نشود |

## ۱۲. مراجع کد و حدود اعتبار

مرجع نهایی رفتار عمومی، implementation در commit مبناست؛ Swagger و مستندات توضیحی در صورت اختلاف با کد، مبنای اول نیستند. مسیرهای زیر برای پیگیری و تطبیق آورده شده‌اند:

- [Router مشترک](../../pkg/adapter/restful/gin/routes/register.go)، [Bootstrap route](../../cmd/bnpl/bootstrap/route.go)
- [Onboarding HTTP routes](../../pkg/adapter/restful/gin/merchantparticipationrs/resource.go)، [DTOها](../../pkg/adapter/restful/gin/merchantparticipationrs/serdser.go)، [Status handler](../../pkg/adapter/restful/gin/merchantparticipationrs/get_wizard_status.go)
- [Draft use case](../../pkg/core/usecase/merchantparticipationuc/onboarding_draft.go)، [Wizard projection](../../pkg/core/usecase/merchantparticipationuc/onboarding_wizard.go)، [Internal advance](../../pkg/core/usecase/merchantparticipationuc/onboarding_advance.go)، [Bootstrap advance](../../cmd/bnpl/bootstrap/onboarding_advance.go)
- [Wizard DB snapshot](../../pkg/adapter/db/postgres/merchantonboardingdraftrp/wizard_status.go)، [Application review](../../pkg/core/model/onboarding_application_review.go)
- [Agreement routes](../../pkg/adapter/restful/gin/agreementrs/resource.go)، [Agreement DTOها و binary response](../../pkg/adapter/restful/gin/agreementrs/serdser.go)، [Master automatic issuance](../../pkg/core/usecase/agreementuc/ensure_onboarding_master.go)، [Annex automatic issuance](../../pkg/core/usecase/agreementuc/ensure_onboarding_annex.go)، [رندر و ذخیره](../../pkg/core/usecase/agreementuc/generation_document.go)، [Gotenberg adapter](../../pkg/adapter/infrastructure/pdf/gotenberg/renderer.go)، [Annex terms](../../pkg/core/model/agreement_terms.go)
- [Payment Link routes](../../pkg/adapter/restful/gin/merchantpaymentlinkrs/resource.go)، [Payment Link DTOها](../../pkg/adapter/restful/gin/merchantpaymentlinkrs/serdser.go)، [Point publication wiring](../../cmd/bnpl/bootstrap/point_payment_link.go)، [Buyer link routes](../../pkg/adapter/restful/gin/paymentlinkrs/resource.go)
- [Success envelope](../../pkg/adapter/restful/gin/serdser/success_response.go)، [Error envelope](../../pkg/adapter/restful/gin/serdser/error_response.go)، [Permissions](../../pkg/core/permission/catalog_merchant_panel.go)، [Workspace middleware](../../pkg/adapter/restful/gin/middleware/merchant_workspace.go)
- [Merchant reference](../../pkg/core/external/merchant/sales_channel_reference.go)، [Local Envoy](../../deploy/gateway/local/envoy/envoy.yaml)، [Hamravesh Envoy](../../deploy/gateway/hamravesh/envoy/envoy.yaml)
- [HTTP Draft E2E](../../test/e2e/merchant_onboarding_draft_http_test.go)، [HTTP Status E2E](../../test/e2e/merchant_onboarding_status_http_test.go)، [Fresh Merchant / master / annex E2E](../../test/e2e/fresh_merchant_master_issuance_test.go)، [Point lifecycle E2E](../../test/e2e/fresh_point_lifecycle_test.go)، [Payment Link HTTP E2E](../../test/e2e/point_payment_link_management_http_test.go)
- سند دامنه: [Merchant Onboarding V1](../architecture/merchant-onboarding-v1.md)؛ راهنمای lane قدیمی Outlet: [Merchant BNPL Enablement](merchant-bnpl-enablement.fa.md).

این نسخهٔ مستند از بازبینی ایستای سورس، wiring، route و تست‌های موجود تهیه شده است. این کار مستندسازی است، نه اجرای محیط واقعی یا ادعای اجرای مجدد suite. هیچ کد اجرایی، قرارداد مالی یا route جدیدی با این سند تغییر نمی‌کند. داده‌ها، UUIDها، تاریخ‌ها و برچسب‌های نمایشی مثال آموزشی‌اند.
