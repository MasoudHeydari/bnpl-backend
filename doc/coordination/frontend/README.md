# هماهنگی BNPL با Frontend

<a id="frontend-001"></a>

## FRONTEND-001: Checkout و Payment Link مطابق وضعیت سرور

**فاز ۵:** دو محصول مستقل‌اند و رد مختص یکی نباید دیگری را ببندد. نسخه و کد طرح از نسخهٔ واقعی انتخاب یا Offer ثابت می‌آیند؛ توضیح پرداخت اولیه از همان طرح است. Preview راهنماست، نه تضمین خرید؛ ماندهٔ واقعی با مبلغ قابل‌مصرف و `purchase_allowed` یکی نیست. تطبیق UI با Generation و Reconfirm، عدم استفاده از OTP نسل قبل و نمایش `cancellation_pending` بدون وعدهٔ استرداد ضروری است. P5-01: داده‌های محدود پس از اتصال CRS پیش از OTP طبق تصمیم مالک محصول حفظ می‌شود. برای خطای عدم دسترسی قابلیت مالی پیشنهاد تکمیل خرید ندهید. پذیرش مشترک UI باز است.
**فاز:** پیش‌نیازهای مستند Checkout/Payment Link و فاز ۴ · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای این جریان‌های رابط بله.

مخزن BNPL مسیرهای REST و [Swagger](../../../gen/swagger) را دارد. مثال: `GET /api/v1/payment-links/{payment_link_token}` می‌تواند لینک فعال و Merchant و نام Outlet را نشان دهد؛ پاسخ resolve یا redirect بانکی موفقیت پرداخت نیست. UI مدیریت، توکن عمومی را فقط به کاربر مجاز نشان دهد؛ هنگام rotate/revoke تازه یا نامعلوم رمز قدیمی را از Log، Analytics و cache پاک نگه دارد. در Online/POS، OTP همان احراز مرحلهٔ Hosted است و credential Terminal نباید به رابط درز کند. Payment Link با ورود عادی مشتری و بدون OTP خرید ادامه می‌یابد. تیم Frontend نسخه API و نگاشت وضعیت‌های واقعی هر endpoint، از جمله pending و expired، را با BNPL تأیید کند؛ تغییرات سمت سرور نباید از UI حدس زده شوند. فرمان‌های قابل تکرار از یک `Idempotency-Key` با همان payload استفاده کنند و ambiguity به refresh/status-read منجر شود. پذیرش: حالت 404/محدودیت نرخ و خطای provider، resume و تأیید واقعی پرداخت، لغو و late success، token rotation و تست کاربر/فروشنده متفاوت. منابع [Partner checkout](../../integration/partner-checkout.en.md)، [Payment Link](../../architecture/payment-link.md)، [FC-009](../financial-core/README.md#fc-009).

**فاز ۶، مسئول Frontend با BNPL:** پس از Resolve و JWT، خرید مستقل را nested بسازید؛ retry همان مشتری با همان کلید و نسخهٔ منبع باشد. `GET /api/v1/payment-links/checkout-sessions/{checkout_session_token}` و `PUT .../selection` / `POST .../confirm` به توکن لینک نیاز ندارند؛ مسیر nested فقط به همان نسخهٔ تاریخی مربوط است. `/checkout/{checkout_session_token}` پس از بازگشت و refresh دوباره احراز کند و وضعیت را از سرور بخواند. Offer واقعی (کد و نسخهٔ طرح، اقساط، سررسید و کارمزد) و تأیید مجدد صریح در `reconfirm_required` لازم است. وضعیت `completed` خودکار است و Verify UI ندارد. Merchant Sales باید فروش تاریخی و وضعیت بدهی/تسویه را جدا نشان دهد. پذیرش: هر دو نوع طرح، بازگشت و refresh پس از revoke، تغییر نسل، کاربر دیگر، خطای سرویس و سابقه پس از تسویه. [راهنمای فارسی](../../frontend/bnpl-frontend.fa.md) و [نمونهٔ JSON](../../frontend/bnpl-frontend.en.md#payment-link-authenticated-customer-checkout-and-browser-return). پذیرش مرورگر/FC مشترک باز و مانع عرضهٔ این تجربه است.

**تخصیص هم‌زمان اعتبار:** پاسخ `CREDIT_REQUEST_RECEIVED` با ۲۰۰ یا ۲۰۲ و شناسهٔ CreditRequest متعلق به کاربر یعنی درخواست در صف یا در حال پردازش است. نبود CreditLimit در این پاسخ عادی است؛ رابط نباید آن را رد، خرابی یا اعطای اعتبار نمایش دهد. وضعیت و سقف نهایی را از API وضعیت بخواند، نه با تکرار پیاپی درخواست تخصیص. سه سناریوی HTTP محلی، رسید یکسان و ثبت یکتای اعتبار را در بازآزمایی تأیید کردند؛ پذیرش رابط واقعی باز است.

<a id="frontend-002"></a>

## FRONTEND-002: نمایش هم‌زمان وضعیت قرارداد و سابقهٔ تسویه
**فاز:** ۴، P4-R03/P4-R04 · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای پذیرش نمایش تسویه بله.

**دامنهٔ کاهش‌یافته:** اقدام لغو جدید و Refund مستقل در رابط فعال نشود. پاسخ ۵۰۳ لغو موفق یا در حال پردازش نیست. وضعیت‌های تاریخی و نمایش تسویهٔ عادی همچنان در دامنه‌اند.

در پاسخ read-only طرح تسویه، `status` وضعیت طرح و `contract_status` وضعیت تجاری قرارداد است. نمایش «قرارداد لغو شد» نباید سابقهٔ «پرداخت قطعی» را حذف کند. `payout`، پرداخت قطعی، اقساط در نوبت، دستور نامعین و ماندهٔ خارج از برنامه را تفکیک می‌کند. `recovery.accepted_amount_minor` موفقیت مالی نیست. معیار پذیرش: طرح completed با قرارداد canceled، مبلغ نامعین غیرصفر، مانده پس از شکست قطعی، و Recovery پذیرفته‌شده ولی حل‌نشده از دید کاربر با هم اشتباه نشوند. مسیر، Permission و Error Envelope موجود تغییر نمی‌کند. منبع: [مرجع API تسویه](../../architecture/fees-and-settlement.fa.md#api-خواندن-کمیسیون-و-تسویه).

<a id="frontend-003"></a>

## FRONTEND-003: ثبت و پیگیری مشارکت پذیرنده در BNPL

**وضعیت:** `integration_pending` · **مانع Production:** برای انتشار جریان
ثبت تازه بله.

Catalog عمومی اینترنت نیست، ولی Workspace معتبر با Permission می‌تواند
پیش از ایجاد پروفایل BNPL طرح‌ها و کانال‌های مجاز نمایش را بخواند. قابلیت
انتخاب برای درخواست اول، صلاحیت اضافه، تأیید طرح و آمادگی فروش چهار وضعیت
جدا هستند. ثبت اولیه می‌تواند بدون Outlet باشد. پنل وضعیت را از
`GET /api/v1/merchant/participation/status` بخواند؛ نبود درخواست وضعیت عادی
است و تاریخچه از فهرست Participation می‌آید. مراحل و شواهد بیرونی نامعلوم
را موفق نمایش ندهید. قبل از عرضه، مجوزهای Workspace واقعی، ساختار REST
نهایی و رفتار UI در وضعیت‌های بدون پروفایل و انتظار تأیید را آزمون کنید.
[قرارداد پیاده‌سازی پنل](../../frontend/merchant-bnpl-enablement.fa.md)،
[راهنمای Wizard بدون شعبه](../../frontend/merchant-bnpl-activation-frontend.fa.md)،
[راهنمای پنل](../../frontend/bnpl-frontend.fa.md) و [GATEWAY-001](../gateway/README.md#gateway-001).

### مرحلهٔ دوم لینک پرداخت: درخواست صدور و پاسخ عمومی

صدور فقط `external_outlet_id` سرویس Merchant را می‌گیرد؛ فرم نباید شناسه
یا نوع Presence را بخواهد. نمای عمومی `outlet_display_name` را نمایش می‌دهد.
ادامهٔ سفارش با همان نشست احرازشده و نسخهٔ تاریخی لینک انجام می‌شود.

### پیگیری FRONTEND-003 پس از بازبینی داخلی

`agreement.effective`، `readiness.local_ready` و Catalog `enabled` برای طرف حقوقی نامنطبق یا تأییدنشده مثبت نیستند. سند منتسب به طرف نامنطبق به‌عنوان اقدام قابل امضا پیشنهاد نمی‌شود؛ کشف طرح‌های منتشرشده برای پذیرندهٔ بدون Profile پابرجاست. برای کدهای ثابت blocker و تفاوت خطای موقت مرجع با عدم صلاحیت تجاری، [راهنمای فرانت‌اند](../../frontend/bnpl-frontend.fa.md) را مبنا قرار دهید. `settlement_readiness` همچنان `unknown` است.

**پیگیری MO-R06-A در FRONTEND-003:** برای
`MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE` پیام «اطلاعات پذیرنده هنوز
همگام نشده» نشان دهید، نه «طرف قرارداد عوض شده» یا «درخواست رد شده».
محصول منتشرشده و تأییدهای قبلی قابل نمایش‌اند، ولی
`agreement.effective`، `readiness.local_ready` و Catalog `enabled` خاموش‌اند
و اقدام پذیرش سند در انتظار معرفی نمی‌شود. نتیجه را پس از همگام‌سازی دوباره
از سرور بخوانید؛ تطابق Subject و سایر شروط برای برگشت آمادگی لازم‌اند.
`settlement_readiness` همچنان `unknown` است.
