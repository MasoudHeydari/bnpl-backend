# هماهنگی BNPL با Merchant Service

Merchant Service مرجع وضعیت تجاری، هویت قانونی و تعلق Outlet و Presence است. BNPL مالک Participation، Financing Eligibility، Terminal، Agreement، Commission و Settlement Policy خودش است. مجازبودن فروشگاه برای آماده‌سازی/فروش، تأیید پرداخت یا مشارکت BNPL نیست.

<a id="merchant-001"></a>

## MERCHANT-001: مرجع Merchant و شناسنامهٔ حقوقی
**فاز:** ۳/۴ · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای قرارداد جدید و صدور سند بله.

[Proto Reference](../../../proto/merchant/reference/v1/merchant_reference.proto) در `GetMerchant`، `merchant_id`، `trade_name`، `commercial_status`، `aggregate_version` و فیلدهای مربوط به هویت قانونی `legal_name` و `registration_id` دارد. نمونه مفهومی: `{"merchant_id":"<merchant-id>","commercial_status":"OPERATIONAL_STATUS_ACTIVE","aggregate_version":7,"legal_name":"<verified-name>","registration_id":"<verified-reference>"}`. تیم Merchant باید مرجع، منشأ صحت و زمان اعتبار داده، enum، وضعیت‌های غیرفعال، و سازگاری نسخه‌ها را تأیید کند. نسخه با تغییر معنی‌دار افزایش یابد؛ replay نسخه یکسان نباید حقیقت تازه تولید کند. دادهٔ ناقص یا مغایر برای صدور/Admission جدید مصرف نشود؛ خریدهای پیشین از مدرک ثابت خود استفاده کنند. پذیرش: نمونهٔ نسخه جدید و replay، تعلیق، نام حقوقی ناقص و ابطال، به‌همراه عدم تغییر سند تاریخی. مرجع [تولید Agreement](../../architecture/agreement-generation-v1.md) و [فاز ۳](../../delivery/phase-3-independent-review.md).

<a id="merchant-002"></a>

## MERCHANT-002: Outlet، Presence و تازگی Projection
**فاز:** ۳، وابستگی ثبت‌شدهٔ Checkout و Payment Link · **اولویت:** بالا · **وضعیت:** `awaiting_confirmation` · **مانع Production:** برای فروشگاه‌ها و Presenceهای واقعی بله.

- قرارداد جاری `GetOutlet(merchant_id, outlet_id)` و `ListMerchantOutlets` با pagination است. هویت Presence مستقل و پایدار برای Payment Link، در [قرارداد پیشنهادی Merchant Presence](../../integration/merchant/contract/proto/parstis/merchant/reference/v1/merchant_presence.proto) جدا از علامت `PHYSICAL`/`VIRTUAL` در Outlet آمده است. مثال مفهومی `merchant_id=<merchant-id>; outlet_id=<outlet-id>; aggregate_version=8; presences=[VIRTUAL]`; این پاسخ به تنهایی شناسهٔ Presence لینک را اثبات نمی‌کند.
- تیم Merchant باید RPC/ACL خصوصی، تعلق Presence، چرخهٔ حذف/تعلیق، ترتیب مستقل Merchant/Outlet/Participation، مجوز topicهای محیط، و reconciliation را در محیط مشترک تأیید کند. پیام نسخهٔ کمتر یا replay نسخهٔ قبلی نباید Projection را عقب ببرد؛ دو payload متناقض در یک نسخه بررسی می‌خواهند. ناپدیدشدن یک Outlet در خواندن ناقص به معنی حذف نیست.
- BNPL در مرجع کهنهٔ شناخته‌شده، مالکیت مغایر یا Presence نامعلوم Admission/ایجاد Link را نمی‌پذیرد. پذیرش: نسخهٔ قدیمی بعد از suspend، publish out-of-order، pagination تکراری، پاسخ گمشده، مالکیت متقاطع و عدم تخریب عملیات مالی تاریخی. فاصله تا پردازش نشانه‌های upstream و مرجع واجد شرایط قابل ثبت باشد. منابع: [سازگاری مرجع](../../integration/merchant/reference-consistency.md)، [schemaهای Kafka](../../integration/merchant/contract/kafka/README.fa.md)، [ساخت لینک](../../architecture/payment-link.md).

**فاز ۶، مسئول Merchant Service، P6-04 تا P6-06:** برای قرارداد **پیشنهادی** `GetPresence(merchant_id, presence_id)`، پاسخ باید شناسهٔ دقیق همان Presence، Merchant، Outlet، نوع، وضعیت عملیاتی و `aggregate_version>0` داشته باشد. وضعیت غیرمجاز با پاسخ خراب یا timeout یکسان گزارش نشود. Active قدیمی نباید Closed/Suspended جدیدتر را نقض کند؛ نوع یا وضعیت متفاوت در نسخهٔ یکسان نیز نباید مجوز بدهد. روش refresh/feed وضعیت Presence، حفظ ترتیب و تازگی، ACL و رفتار در پاسخ متناقض باید با Merchant توافق شوند. Resolve عمومی از تصویر محلی استفاده می‌کند؛ پذیرش خرید جدید به کنترل معتبر مرجع و حصار محلی متکی است، بدون تراکنش مشترک بین BNPL و Merchant. نبود قرارداد Presence تأییدشده مانع عرضه است.

**تعلق و تاریخچه:** چند لینک مستقل برای یک Presence مجاز است و هر خرید به نسخهٔ دقیق منبع خود متصل می‌ماند. فهرست، مشاهده، lifecycle، تاریخچه و replay تابع workspace و دامنهٔ کنونی Outlet هستند: `ALL_OUTLETS` فقط برای Merchant معتبر؛ `SELECTED_OUTLETS=[]` یعنی هیچ Outlet مجازی و فهرست خالی. ابطال خرید تازه را می‌بندد، نه مشاهده، بازپرداخت یا تسویهٔ تعهد قبلی. پذیرش مشترک: حالت‌های مختلف Presence، مغایرت شناسه و نسخه، workspace تک‌شعبه/خالی و فروش موفق پس از ابطال. [مسیرهای مدیریت](../../../pkg/adapter/restful/gin/merchantpaymentlinkrs/resource.go)، [حصار منبع](../../../pkg/core/merchantadmission/payment_link.go) و [GATEWAY-004](../gateway/README.md#gateway-004).

<a id="merchant-003"></a>

## MERCHANT-003: مالکیت Participation و شواهد بیرونی

**فاز ۵:** ترجیح Merchant صرفاً راهنماست؛ مشتری CreditKind را انتخاب می‌کند. کانال از احراز Terminal/مسیر سرور به دست می‌آید؛ تکرار کلید سفارش نباید هویت کانال یا دادهٔ تجاری را عوض کند. پس از پرداخت معتبر، تأیید فروشنده همچنان لازم است. پایان مهلت `verify_pending` به `cancellation_pending` می‌رود؛ به معنی بازپرداخت، لغو قطعی یا آزادسازی اعتبار نیست. پذیرش پیشنهادی: تکرار سفارش در همان کانال، خطای تضاد بین کانال‌ها و عدم تأیید دیررس. پذیرش تیم Merchant هنوز ثبت نشده است.
**فاز:** ۳ · **اولویت:** بالا · **وضعیت:** `awaiting_confirmation` · **مانع Production:** برای ثبت و فروش تازه در مدل جدید.

**مالکیت تأییدشدهٔ محصول:** Merchant ثبت پایه، هویت حقوقی، وضعیت تجاری، Outlet/Presence و عضویت را اداره می‌کند. BNPL درخواست Participation، بررسی، تأیید، پذیرش Agreement و فعال‌سازی را از مسیر HTTP خودش اداره می‌کند. `ReportProgress`، درخواست Kafka، READY متعلق به Merchant و شرایط اعتباری اظهارشده قرارداد اجرایی این جریان نیستند.

**در انتظار تأیید Merchant/Identity:** نگاشت نسخه‌دار `external_merchant_id` به `external_subject_id` همراه منشأ، کاردینالیتی، تغییر و ابطال؛ شاهد معتبر آمادگی تسویه، مرجع مقصد بانکی و امکان اتکا در ثبت و فروش تازه؛ مرجع اختیار امضا، دامنه و اعتبار؛ و معنای نسخهٔ مستقل Merchant/Outlet/Presence. DTO/رویداد آینده پیشنهاد است و قرارداد تازه‌ای فعال نشده است. ACTIVE تجاری یا وضعیت محلی به معنی آمادگی تسویه نیست. تا تأیید، مسیر اتصال جدید آمادهٔ Production نیست. [معماری](../../architecture/merchant-participation-agreements.fa.md) و [IDENTITY-003](../identity/README.md#identity-003).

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
