# Kafka: درخواست‌های BNPL و چرخهٔ عمر Merchant

> **سند تاریخی:** تعریف‌های قدیمی Participation، اظهارنامه، callback و READY در این بسته دیگر قرارداد اجرایی BNPL نیستند. فایل‌ها برای سابقه نگه‌داری شده‌اند؛ از آن‌ها برای ساخت Consumer، تغییر Proto یا Cutover استفاده نکنید. [راهنمای جاری](../../README.md).

> **BNPL Phase 3:** مصرف‌کنندهٔ تاپیک `participation.requests` و callbackهای
> `ReportProgress` از Runtime حذف شده‌اند. درخواست مشارکت از پنل/ادمین HTTP
> (`/api/v1/merchant/participation-requests`, `/api/v1/admin/merchant/participation-requests`)
> مدیریت می‌شود. BNPL همچنان lifecycle Reference مرچنت/شعبه را برای projection
> تجاری مصرف می‌کند. جزئیات معماری:
> [`architecture/merchant-participation-agreements.fa.md`](../../../architecture/merchant-participation-agreements.fa.md).

| مقصد Dev | انواع پیام | Kafka key |
|---|---|---|
| `merchant.business.line.participation.requests.v1` | `merchant_business_line_participation_requested` | UUID مرچنت، UTF-8 |
| `merchant.lifecycle.events.v1` | merchant_created / merchant_updated / merchant_activated / merchant_suspended / merchant_reactivated / merchant_closed | UUID مرچنت، UTF-8 |
| `merchant.outlet.lifecycle.events.v1` | outlet_created / outlet_profile_updated / outlet_address_replaced / outlet_activated / outlet_enamad_attested / outlet_suspended / outlet_reactivated / outlet_closed / outlet_business_line_enabled / outlet_business_line_disabled | UUID شعبه، UTF-8 |

تمام پیام‌ها JSON UTF-8 با فیلدهای top-level هستند. Schemaها و fixtureهای قابل استفاده کنار این سند هستند. شناسه‌های UUID باید canonical باشند. `occurred_at` زمان RFC 3339 به UTC، `correlation_id` رشتهٔ ردیابی و نه شناسهٔ کسب‌وکار است. محیط محصول و اطلاعات اظهارشده در event نمی‌آیند. اعلان درخواست اولیه و اعلان اصلاح از یک event type استفاده می‌کنند؛ event اصلاح شناسهٔ تازه و همان request با revision جدید دارد. فرستنده payload و مقصد را با درخواست در outbox هم‌تراکنش ثبت می‌کند.

| Header | مقدار |
|---|---|
| `x-event-id` | همان `event_id` |
| `x-event-type` | همان `event_type` |
| `x-schema-version` | رشتهٔ `1` |
| `x-aggregate-type` | به‌ترتیب `merchant_enrollment`، `merchant` یا `merchant_outlet` |
| `x-aggregate-id` | UUID همان aggregate؛ برای Enrollment همان merchant_id، برای Outlet همان outlet_id |
| `x-correlation-id` | اختیاری؛ اگر هست با payload یکی باشد |

Lifecycle یک قرارداد انتشار جدید برای اثرهای موجود است، نه ثبت دوبارهٔ mutation. `aggregate_version` به‌ازای هر Merchant یا Outlet به شکل monotonic تولید شود؛ برای Outlet تغییر enablement هم باید همین نسخهٔ feed را جلو ببرد (نسخه‌های مستقل دو جدول را با هم مقایسه نکنید). وضعیت را از Reference بازیابی کنید؛ دادهٔ Lifecycle را به‌عنوان مجوز یا تصمیم مالی ذخیره نکنید. بین تاپیک‌ها ترتیب سراسری وجود ندارد. تکراری را با event_id حذف کنید و با نسخهٔ قدیمی projection را عقب نبرید. روی gap یا snapshot نامعلوم، Reference را دوباره بگیرید. تعلیق مرچنت هر cache متعلق به شعب آن را هم نامعتبر می‌کند.

Consumer پیشنهادی: client ID=`bnpl`، group=`bnpl-merchant-participation-consumer-group`. برای Lifecycle می‌توان group جدا تعریف کرد. روی دریافت Participation، envelope و سازگاری header/value/key را بررسی کنید، با GET درخواست و revision جاری را احراز کنید، سپس dedup پایدار event، پردازش `request_id + declaration_revision`، نتیجه و callback outbox را commit کنید. offset بعد از نتیجهٔ پایدار یا handoff پایدار ثبت شود. پیام غیرقابل‌پردازش را بعد از ثبت پایدارِ خطا و بدون اطلاعات حساس به `bnpl.consumer.quarantine.v1` هدایت کنید؛ شکست موقت زیرساخت مستقیم quarantine نشود.

**Cutover Dev:** همان تاپیک participation با پسوند `.v1` نگه داشته می‌شود؛ پیش از start نسخهٔ جدید باید نبود پیام قدیمی قابل مصرف و نبود ناشر قدیمی با هم بررسی شود، از جمله outboxهای retry در DB. مصرف‌کننده و ناشر قدیمی/جدید همزمان فعال نباشند. اگر بررسی ناموفق است، rollout متوقف و روش cutover جداگانه تصویب شود. این بسته مجوز purge تاپیک یا حذف داده نیست. تاپیک Lifecycle، provision و ACL لازم دارد؛ وجود نام در inventory یا این سند به معنی آماده بودن broker نیست. پیکربندی، هویت شبکه و ACL واقعی Dev/Production جدا تحویل می‌شود.

## Participation Lifecycle
- Topic: `merchant.business.line.participation.events.v1`؛ کلید Kafka: `merchant_id` canonical به UTF-8؛ `x-aggregate-type=merchant_business_line_participation` و `x-aggregate-id=request_id`. این Topic از requests مستقل است.
- یک event برای هر ایجاد یا تغییر پایدار snapshot. `merchant_business_line_participation_suspended` فقط READY→SUSPENDED؛ `merchant_business_line_participation_reactivated` فقط SUSPENDED→READY؛ سایر تغییرها با `merchant_business_line_participation_changed`. برای ایجاد اولیه `previous_status=null` و status برابر REQUESTED است. تغییر snapshot بدون تغییر status می‌تواند هر دو status برابر داشته باشد.
- event شامل request_id، merchant_id، business_line_code و aggregate_version است؛ هیچ اظهارنامه، Credential یا Issue کاربری در آن نیست. انتشار از outbox هم‌تراکنش و فقط پس از commit. از نتیجهٔ event برای ایجاد حساب، callback مجدد یا بازکردن فروش استفاده نکنید؛ کارش نوسازی projection و ابطال کش است. کلید Kafka داده‌های همان Merchant را هم‌پارتیشن می‌کند؛ مصرف‌کننده همچنان تکرار، تأخیر و gap را تحمل کند.
