# هماهنگی BNPL با Merchant Service

Merchant Service مرجع وضعیت تجاری، هویت قانونی و تعلق و ویژگی‌های Outlet است. BNPL مالک Participation، Financing Eligibility، Terminal، Agreement، Commission و Settlement Policy خودش است. مجازبودن فروشگاه برای آماده‌سازی/فروش، تأیید پرداخت یا مشارکت BNPL نیست.

<a id="merchant-001"></a>

## MERCHANT-001: مرجع Merchant و شناسنامهٔ حقوقی
**فاز:** ۳/۴ · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای قرارداد جدید و صدور سند بله.

[Proto Reference](../../../proto/merchant/reference/v1/merchant_reference.proto) در `GetMerchant`، `merchant_id`، `trade_name`، `commercial_status`، `aggregate_version` و فیلدهای مربوط به هویت قانونی `legal_name` و `registration_id` دارد. نمونه مفهومی: `{"merchant_id":"<merchant-id>","commercial_status":"OPERATIONAL_STATUS_ACTIVE","aggregate_version":7,"legal_name":"<verified-name>","registration_id":"<verified-reference>"}`. تیم Merchant باید مرجع، منشأ صحت و زمان اعتبار داده، enum، وضعیت‌های غیرفعال، و سازگاری نسخه‌ها را تأیید کند. نسخه با تغییر معنی‌دار افزایش یابد؛ replay نسخه یکسان نباید حقیقت تازه تولید کند. دادهٔ ناقص یا مغایر برای صدور/Admission جدید مصرف نشود؛ خریدهای پیشین از مدرک ثابت خود استفاده کنند. پذیرش: نمونهٔ نسخه جدید و replay، تعلیق، نام حقوقی ناقص و ابطال، به‌همراه عدم تغییر سند تاریخی. مرجع [تولید Agreement](../../architecture/agreement-generation-v1.md) و [فاز ۳](../../delivery/phase-3-independent-review.md).

<a id="merchant-002"></a>

## MERCHANT-002: Outlet، ویژگی‌های حضور و تازگی مرجع

**وضعیت:** تأیید مرجع بیرونی و پذیرش مشترک در انتظار است.

- تصمیم مرحلهٔ دوم: لینک به Outlet تعلق دارد. ویژگی‌های `PHYSICAL` و
  `VIRTUAL` در همان Outlet می‌مانند. حضور شناسه، نسخه یا چرخهٔ مستقل ندارد.
  پیشنهاد تاریخی `GetPresence` مبنای توسعه یا استقرار نیست.
- مرجع مالکیت و وضعیت تجاری Merchant و Outlet و نسخهٔ مستقل هرکدام باید
  تأیید شود. `payment_link` مستقل از Online/POS و مجوز ساخت Terminal است.
  Outlet صرفاً آماده‌سازی سفارش، محل فروش محسوب نمی‌شود.
- پذیرش مشترک: تغییر وضعیت و نسخهٔ مستقل، نسخهٔ قدیمی بعد از تعلیق،
  مالکیت مغایر، ناپدیدشدن از صفحهٔ ناقص، Workspace تک‌شعبه/خالی و حفظ
  بازیابی مالی تاریخی. ترتیب رویداد و تازگی میان‌سرویسی هنوز نیازمند تأیید است.
  [معماری لینک](../../architecture/payment-link.md)

## MERCHANT-003: مالکیت Participation و شواهد بیرونی

**فاز ۵:** ترجیح Merchant صرفاً راهنماست؛ مشتری CreditKind را انتخاب می‌کند. کانال از احراز Terminal/مسیر سرور به دست می‌آید؛ تکرار کلید سفارش نباید هویت کانال یا دادهٔ تجاری را عوض کند. پس از پرداخت معتبر، تأیید فروشنده همچنان لازم است. پایان مهلت `verify_pending` به `cancellation_pending` می‌رود؛ به معنی بازپرداخت، لغو قطعی یا آزادسازی اعتبار نیست. پذیرش پیشنهادی: تکرار سفارش در همان کانال، خطای تضاد بین کانال‌ها و عدم تأیید دیررس. پذیرش تیم Merchant هنوز ثبت نشده است.
**فاز:** ۳ · **اولویت:** بالا · **وضعیت:** `awaiting_confirmation` · **مانع Production:** برای ثبت و فروش تازه در مدل جدید.

**مالکیت تأییدشدهٔ محصول:** Merchant ثبت پایه، هویت حقوقی، وضعیت تجاری، Outlet، ویژگی‌های آن و عضویت را اداره می‌کند. BNPL درخواست Participation، بررسی، تأیید، پذیرش Agreement و فعال‌سازی را از مسیر HTTP خودش اداره می‌کند. `ReportProgress`، درخواست Kafka، READY متعلق به Merchant و شرایط اعتباری اظهارشده قرارداد اجرایی این جریان نیستند.

**در انتظار تأیید Merchant/Identity:** نگاشت نسخه‌دار `external_merchant_id` به `external_subject_id` همراه منشأ، کاردینالیتی، تغییر و ابطال؛ شاهد معتبر آمادگی تسویه، مرجع مقصد بانکی و امکان اتکا در ثبت و فروش تازه؛ مرجع اختیار امضا، دامنه و اعتبار؛ و معنای نسخهٔ مستقل Merchant/Outlet. DTO/رویداد آینده پیشنهاد است و قرارداد تازه‌ای فعال نشده است. ACTIVE تجاری یا وضعیت محلی به معنی آمادگی تسویه نیست. تا تأیید، مسیر اتصال جدید آمادهٔ Production نیست. [معماری](../../architecture/merchant-participation-agreements.fa.md) و [IDENTITY-003](../identity/README.md#identity-003).

<a id="merchant-004"></a>

## MERCHANT-004: درخواست Refund در برابر نتیجهٔ قطعی
**فاز:** ۴، P4-07 · **اولویت:** حیاتی · **وضعیت:** `proposed` · **مانع Production:** برای Refund خودکار بله.

**دامنهٔ کاهش‌یافته: Deferred.** جریان درخواست Refund مستقل خارج از دامنه است؛ درخواست فروشنده نشانهٔ جابه‌جایی پول نیست.

درخواست Merchant فقط Intent با هویت External Merchant و مرجع Contract/خرید است. قرارداد درخواست و رسید قطعی جدا باشند. مثال مفهومی: `merchant_request_id + external_merchant_id + original_purchase_reference`; رویداد قطعی در [FC-006](../financial-core/README.md#fc-006) تعریف می‌شود. تیم Merchant لازم است مرجع correlation و replay را با FC هماهنگ کند؛ ارسال دوبارهٔ یک ID با payload متفاوت پذیرفته نشود. بدون پاسخ معتبر FC وضعیت مالی موفق، Recovery یا Settlement اصلاح‌شده اعلام نشود. پذیرش: درخواست عادی، رد مالکیت، retry، رد FC و Refund قطعی با چند رخداد تجمعی.

<a id="merchant-005"></a>

## MERCHANT-005: وضعیت تجاری قرارداد و سابقهٔ پرداخت فروشنده
**فاز:** ۴، P4-R03/P4-R04/P4-R05 · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای پذیرش reconciliation سمت فروشنده بله.

**دامنهٔ کاهش‌یافته:** آغاز Cancellation و Refund مستقل به تعویق افتاده است. سابقهٔ پرداخت قطعی و معنای وضعیت قرارداد برای داده‌های قبلی حفظ می‌شوند.

خروجی فقط‌خواندنی طرح تسویه، سابقهٔ پرداخت قطعی را مستقل از لغو قرارداد و ماندهٔ Recovery حفظ می‌کند. پذیرش درخواست Refund یا Cancellation از طرف Merchant مدرک برگشت وجه نیست. تست مشترک باید یک لغو پس از payout قطعی و دریافت Refund دیررس را با [تعبیر Financial Core](../financial-core/README.md#fc-008) و [نمای کاربری](../frontend/README.md#frontend-002) تطبیق دهد. مسیر و سطح دسترسی Merchant تغییر نکرده‌اند.

**فاز ۶، P6-10:** Merchant Sales سابقهٔ فروش موفق را از وضعیت فعلی بدهی و تسویه جدا می‌خواند و فقط Outletهای مجاز کنونی را شامل می‌شود. Payment Link بعد از نتیجهٔ مالی معتبر خودکار و Online/POS پس از Verify موجود تکمیل می‌شود. `payment_pending` یا Checkout ناتمام فروش موفق نیست. تیم Merchant مصرف idempotent رویداد completion، حوزهٔ fulfillment و ارجاع به نسخهٔ تاریخی منبع بدون توکن عمومی را تأیید کند. Cancellation/Refund جدید خارج از دامنه است. پذیرش مشترک: تاریخچه پس از بازپرداخت، تغییر وضعیت بدهی یا ابطال لینک در همان محدودهٔ Merchant. [نمای رابط](../../frontend/bnpl-frontend.en.md).
