# هماهنگی BNPL با Infrastructure / Operations

فعال‌سازی provider، انتشار secret، ACL، استقرار چند replica و SLO بر عهدهٔ عملیات محیط هدف است. بیلد و آزمون محلی یا Docker آزمایشی به منزلهٔ انتشار نیست.

<a id="infra-001"></a>

## INFRA-001: آمادگی endpoint، TLS و Kafka
**فاز:** ۱–۶ · **اولویت:** حیاتی · **وضعیت:** `integration_pending` · **مانع Production:** برای قابلیت‌های متکی به provider بله.

تیم عملیات endpoint و TLS احراز‌شده Merchant/CRS/FC/Notification/credit assessment، secret store، ACL محدود به topicهای واقعی، مصرف replica و مقاصد مجاز را مستند کند؛ Identity Organization یا MerchantSettlement پیشنهادی قبل از تأیید upstream فعال نشوند. مثال تحویل بدون secret: نام provider و revision، هویت سرویس، نام topic/consumer group محیط آزمایشی، سند grant و نتایج lease/timeout/replay. خطاهای اتصال باید بی‌اثر مالی و قابل مشاهده باقی بمانند؛ replay همراه dedupe و Idempotency در برابر worker/replica جدید اثبات شود. پذیرش: mTLS، principal مجاز و نامجاز، قطع موقت، lag/DLQ یا معادل عملیاتی، و تست واقعی FC/Notification به‌تفکیک. موضوع مالی در [FC-009](../financial-core/README.md#fc-009)، فهرست providerها در [چک‌لیست](../../integration/external-services-checklist.md).

<a id="infra-002"></a>

## INFRA-002: Redis، مالکیت Proxy و رؤیت‌پذیری
**فاز:** پیش‌نیازهای Checkout/Payment Link و پردازش تسویه · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای Public Resolve و ظرفیت ادعایی بله.

`CACHE_PROVIDER=redis` و limiter لازم Production، proof proxy فقط از secret store در هر دو سمت، و آزمون کارکرد شمارنده میان replicaها لازم‌اند. مثال test evidence: پاسخ denied تحت بار خارج بودجه و blocked در نبود Redis، بدون بازتاب token. مهلت و backoff واقعی، شاخص‌های انتظار Settlement/Recovery و auto-complete lag، و روش بررسی دستور unresolved توافق شوند. این مفاهیم جای منبع حقیقت FC را نمی‌گیرند. پذیرش: آزمون محیط مشترک برای قطر ظرفیت مجاز و مدت SLA، خرابی Redis و duplicate/retry، و ثبت SLO واقعی نه استنتاج از آزمون SQL محلی. منابع [آمادگی Production](../../delivery/production-readiness.md)، [کارایی](../../delivery/performance-report.md) و [GATEWAY-004](../gateway/README.md#gateway-004).

**فاز ۶، مسئول Infrastructure/Gateway، P6-09:** Production به Redis مشترک، محدودیت client و link و proof خارج از Git نیاز دارد. شمارندهٔ مشتری معتمد پیش از خواندن لینک مصرف می‌شود و شمارندهٔ لینک فقط برای لینک معتبر و قابل استفاده با fingerprint است؛ حد مجاز باید برای لینک مشترک پرتردد و IP مشترک کاربران تنظیم شود. پذیرش در Hamravesh/Darkoob: شمارنده با تعویض replica ریست نشود، TTL کار کند، خرابی Redis هنگام Resolve قابل رؤیت و fail-closed باشد، health/readiness و alert متناسب برقرار شوند و token/IP/proof به logs بیرونی نروند. Endpoint و ACL سرویس‌ها و Outbox/consumer lag را ثبت کنید. بار و soak عادی HTTP برای Resolve و Hosted Checkout را در محیط مشترک با p95/p99، error rate، Redis، I/O و فشار DB جداگانه بسنجید. نمونهٔ محلی یا benchmark به معنی SLA یا deploy نیست. [Gateway](../gateway/README.md#gateway-004) و [تنظیمات](../../../.env.example). مانع عرضه بله؛ تنظیم و پایش واقعی هنوز تأیید نشده‌اند.

**شاهد محلی فاز ۶:** Redis واقعی ۷٫۴٫۲ در کانتینر موقت روی loopback، افزایش اتمی، حفظ TTL اولیه، شروع بازهٔ جدید پس از انقضا، شمارندهٔ مشترک بین دو نمونهٔ مستقل و تطابق Retry-After با TTL را در آزمون هدفمند Race نشان داد. این آزمون، Redis، TLS/ACL، مسیر Proxy و ظرفیت محیط هدف را تأیید نمی‌کند؛ وضعیت `integration_pending` و مسئولیت پذیرش مشترک پابرجاست.

<a id="infra-003"></a>

## INFRA-003: PDF خصوصی و نقش Runtime پایگاه داده
**فاز:** ۳/۴ · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای اسناد حقوقی و کنترل داده بله.

تیم عملیات `PDF_RENDERER_PROVIDER=gotenberg` غیر dev، محدودیت دریافت شبکه renderer، حفاظت ذخیرهٔ سند، و نقش‌های مجزای migrator/runtime را مطابق راهنما تأیید کند. نمونه گزارش: render PDF فارسی چندصفحه، فایل محافظت‌شده، grant دقیق و شکست آزمون دسترسی role نامجاز بدون داده حساس. خرابی renderer نباید پذیرش/Snapshot ناقص بسازد؛ کلید idempotency یا فایل Hash-addressed باید از duplication داده حقوقی جلوگیری کند. تنظیمات I/O موقت آزمون پیش‌شرط Production نیستند. پذیرش: render واقعی، رد fetch خارجی، recover از timeout، و وارسی grant و registry پیش از در دسترس بودن worker/HTTP. منابع: [PDF](../../architecture/pdf-renderer.md)، [نقش‌ها](../../architecture/database-roles.md)، [invariants](../../architecture/database-invariants.md).

<a id="infra-004"></a>

## INFRA-004: پایش و ارجاع تسویه و بازیابی نامعین
**فاز:** ۴، P4-R01/P4-R03/P4-R05 · **اولویت:** بالا · **وضعیت:** `proposed` · **مانع Production:** برای پذیرش rollout جریان مالی بله.

**دامنهٔ کاهش‌یافته:** فعال‌سازی و پایش rollout مربوط به Cancellation/Refund/Recovery و صف بررسی دستی آن‌ها به تعویق افتاده؛ پایش dispatch و تطبیق تسویهٔ عادی، سن دستور نامعین و هشدار عملیاتی همچنان شرط انتشارند.

وجود دستور پایدار به معنی ارسال یا دریافت وجه نیست. شیوهٔ پایش قدیمی‌ترین دستور حل‌نشده، تأخیر dispatch/reconciliation، مغایرت نتیجه، شکست قطعی با مانده، تأخیر و شکاف ترتیب Refund، مانده و سن Recovery، تعارض لغو/بازیابی و صف بررسی دستی را در محیط مشترک تعیین کنید. نمودار فقط برچسب‌های کم‌تنوع مانند دستهٔ وضعیت و قابلیت دارد؛ شناسهٔ قرارداد یا فروشنده فقط در log دسترسی‌محدود برای تطبیق استفاده شود. پذیرش: تزریق توقف کارگر قبل/بعد از RPC و فقدان قابلیت Lookup در محیط غیرتولیدی؛ هشدار به مالک کشیک برسد و پس از دریافت شاهد معتبر طبق runbook بسته شود. وضعیت ثبت‌شده در این سند تأیید محیط واقعی نیست. وابستگی‌ها: [FC-003](../financial-core/README.md#fc-003)، [FC-004](../financial-core/README.md#fc-004)، [FC-005](../financial-core/README.md#fc-005)، [BNPL-OPS-004](../bnpl-operations/README.md#bnpl-ops-004).

### مرحلهٔ دوم لینک شعبه

مدل جدید به سرویس جداگانهٔ Presence یا متغیر محیطی تازه نیاز ندارد.
Redis و اثبات منشأ Gateway همان الزام قبلی‌اند. آزمون ایزولهٔ Redis و
اعتبارسنجی Envoy جای آزمون مسیر واقعی تولید یا ظرفیت بار را نمی‌گیرد.

### پیگیری INFRA-001 و INFRA-003 پس از بازبینی داخلی

پاسخ موفق اما ناسازگار Merchant خطای پروتکل است، نه عدم صلاحیت تجاری. دربارهٔ mTLS، grantهای جداگانه، URL واقعی یا runtime سرویس ارائه‌دهنده ادعای پذیرش نداریم. سناریوهای هم‌زمانی و بررسی نقش PostgreSQL مربوط به محیط آزمون جداگانه‌اند، نه تغییر تنظیمات Production.

### حفاظت stdout و Loki در INFRA-002

خروجی access log در هر دو Envoy تنها فیلدهای عملیاتی مجاز را می‌فرستد؛ URL کامل، مسیر خام، query، Referer، اعتبارنامه‌ها، هدرهای اعتماد و بدنه‌ها نباید به stdout یا Loki برسند. Envoy 1.40.2 در کانتینر بدون شبکه اعتبارسنجی و با سرویس بالادستی ساختگی اجرا شد؛ همهٔ ۳۰ رکورد لاگ مورد انتظار بررسی شدند. این شاهد، انتقال به Loki یا سابقهٔ افشای واقعی را تأیید یا رد نمی‌کند. اگر نسخهٔ متاثر مستقر بوده، بررسی تاریخچه و رسیدگی به توکن یا اعتبارنامهٔ افشاشده فقط با دسترسی و مجوز عملیات انجام شود. پیش از rollout، digest و redaction را در مسیر واقعی stdout تا Loki با مقادیر ساختگی کنترل کنید. [گزارش تحویل](../../delivery/envoy-access-log-security-remediation.fa.md).


### ساخت و اعتبارسنجی Envoy Hamravesh در INFRA-002

هدف image خروجی Hamravesh را پیش از ساخت رندر می‌کند؛ Push همچنان ساخت، رندر یا استقرار انجام نمی‌دهد. نسخهٔ 1.40.2، مسیر و روش گواهی، ورودی‌های Darkoob و entrypoint حفظ شده‌اند. منابع این ریپو فقط خروجی Hamravesh همین ریپو را تعریف می‌کنند و جای renderer یا مالکیت platform-infra را نمی‌گیرند. آزمون ایزوله شاهد استقرار نیست. Local، تنظیمات واقعی و گردش‌کار آن تغییر نکردند. [روش ساخت و کنترل](../../../deploy/gateway/README.md).
