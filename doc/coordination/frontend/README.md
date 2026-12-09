# هماهنگی BNPL با Frontend

<a id="frontend-001"></a>

## FRONTEND-001: Checkout و Payment Link مطابق وضعیت سرور

**فاز ۵:** دو محصول مستقل‌اند و رد مختص یکی نباید دیگری را ببندد. نسخه و کد طرح از نسخهٔ واقعی انتخاب یا Offer ثابت می‌آیند؛ توضیح پرداخت اولیه از همان طرح است. Preview راهنماست، نه تضمین خرید؛ ماندهٔ واقعی با مبلغ قابل‌مصرف و `purchase_allowed` یکی نیست. تطبیق UI با Generation و Reconfirm، عدم استفاده از OTP نسل قبل و نمایش `cancellation_pending` بدون وعدهٔ استرداد ضروری است. P5-01: داده‌های محدود پس از اتصال CRS پیش از OTP طبق تصمیم مالک محصول حفظ می‌شود. برای خطای عدم دسترسی قابلیت مالی پیشنهاد تکمیل خرید ندهید. پذیرش مشترک UI باز است.
**فاز:** پیش‌نیازهای مستند Checkout/Payment Link و فاز ۴ · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای این جریان‌های رابط بله.

مخزن BNPL مسیرهای REST و [Swagger](../../../gen/swagger) را دارد. مثال: `GET /api/v1/payment/links/{token}` می‌تواند لینک فعال و Merchant/Presence را نشان دهد؛ پاسخ resolve یا redirect بانکی موفقیت پرداخت نیست. UI مدیریت، توکن عمومی را فقط به کاربر مجاز نشان دهد؛ هنگام rotate/revoke تازه یا نامعلوم رمز قدیمی را از Log، Analytics و cache پاک نگه دارد. در سناریوی ورود، OTP احراز گردش مشتری است و credential Terminal نباید در رابط Hosted درز کند. تیم Frontend نسخه API و نگاشت وضعیت‌های واقعی هر endpoint، از جمله pending و expired، را با BNPL تأیید کند؛ تغییرات سمت سرور نباید از UI حدس زده شوند. فرمان‌های قابل تکرار از یک `Idempotency-Key` با همان payload استفاده کنند و ambiguity به refresh/status-read منجر شود. پذیرش: حالت 404/محدودیت نرخ و خطای provider، resume و تأیید واقعی پرداخت، لغو و late success، token rotation و تست کاربر/فروشنده متفاوت. منابع [Partner checkout](../../integration/partner-checkout.en.md)، [Payment Link](../../architecture/payment-link.md)، [FC-009](../financial-core/README.md#fc-009).

<a id="frontend-002"></a>

## FRONTEND-002: نمایش هم‌زمان وضعیت قرارداد و سابقهٔ تسویه
**فاز:** ۴، P4-R03/P4-R04 · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای پذیرش نمایش تسویه بله.

**دامنهٔ کاهش‌یافته:** اقدام لغو جدید و Refund مستقل در رابط فعال نشود. پاسخ ۵۰۳ لغو موفق یا در حال پردازش نیست. وضعیت‌های تاریخی و نمایش تسویهٔ عادی همچنان در دامنه‌اند.

در پاسخ read-only طرح تسویه، `status` وضعیت طرح و `contract_status` وضعیت تجاری قرارداد است. نمایش «قرارداد لغو شد» نباید سابقهٔ «پرداخت قطعی» را حذف کند. `payout`، پرداخت قطعی، اقساط در نوبت، دستور نامعین و ماندهٔ خارج از برنامه را تفکیک می‌کند. `recovery.accepted_amount_minor` موفقیت مالی نیست. معیار پذیرش: طرح completed با قرارداد canceled، مبلغ نامعین غیرصفر، مانده پس از شکست قطعی، و Recovery پذیرفته‌شده ولی حل‌نشده از دید کاربر با هم اشتباه نشوند. مسیر، Permission و Error Envelope موجود تغییر نمی‌کند. منبع: [مرجع API تسویه](../../architecture/fees-and-settlement.fa.md#api-خواندن-کمیسیون-و-تسویه).
