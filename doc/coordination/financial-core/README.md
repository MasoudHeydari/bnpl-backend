# هماهنگی BNPL با Financial Core

Financial Core تنها مرجع اجرای پرداخت، انتقال و اصلاح ثبت مالی است. BNPL شرایط تجاری، دستور، وضعیت انتظار، مستندات تاریخی و پیگیری تطبیق را نگه می‌دارد. `Accepted` رسید پذیرش دستور است و به معنای انتقال پول نیست. مستندهای `proto/financial/` در این مخزن قرارداد مورد نیاز BNPL را نشان می‌دهند؛ وجودشان به معنی انتشار یا تأیید سرویس Financial Core نیست. هیچ‌یک از موارد زیر آزمون اتصال واقعی یا تأیید تیم مقابل ندارد.

در تمام نمونه‌ها مبالغ به واحد خرد صحیح‌اند، شناسه‌ها نمونه‌اند و نام فیلدهای جدید با برچسب «پیشنهادی» مشخص شده است. احراز هویت با هویت سرویس در ارتباط خصوصی و محدود به RPC یا topic موردنیاز است؛ JWT کاربر، شناسه داخلی BNPL و محتوای آزاد پیام خطا جای مرز اعتماد نیستند.

<a id="fc-001"></a>

## آمادگی مقصد تسویه برای خرید بدون شعبه

[قرارداد رسمی آمادگی مقصد](../../../proto/parstis/financial/payoutdestination/v1/merchant_settlement_readiness.proto)
از نسخهٔ FC `4d7696e649557d44a4d5566f6680a3682a3ce83e` وارد شده است.
آداپتر خواندنی از همان اتصال FC و شناسهٔ همبستگی استفاده می‌کند.
`NOT_READY` یک نتیجهٔ تجاری است، نه قطعی ارتباط. مشاهدهٔ مقصد به معنی
رزرو آن نیست و BNPL زوج شناسه و نسخه را برای همان Checkout ثابت نگه می‌دارد.

ترتیب تأییدشدهٔ FC برای موقعیت مالی جدید:

1. `GetMerchantSettlementReadiness` فقط با `merchant_id`. زوج مقصد
   برگشتی برای Checkout ثبت می‌شود و در مراحل بعد جایگزین نمی‌شود.
2. `RecordMerchantEntitlement` با همان زوج در `settlement_destination`
   و منشأ پایدار قرارداد. پاسخ فعلی فقط شناسهٔ تعهد و وضعیت replay دارد.
3. `ActivateNewPosition` برای موقعیت جدید با شناسهٔ پیشنهادی BNPL،
   شناسهٔ درخواست پایدار و مستقل، مرجع تعهد و
   `expected_position_version=1`. مرجع و نسخهٔ پذیرفته‌شدهٔ FC برای
   مرحلهٔ بعد ذخیره می‌شوند. اگر موقعیت همان دامنه از قبل فعال است، مرجع
   همان موقعیت استفاده می‌شود؛ نبود مرجع مجوز ساخت UUID جایگزین نیست.
4. `RequestSettlement` با شناسهٔ درخواست مستقل، منشأ همان تعهد، نسخهٔ
   پذیرفته‌شدهٔ موقعیت، همان زوج مقصد و `provider_code` مصوب محیط.
   `settlement_group_id` ارسال نمی‌شود. برگشت شناسه‌های allocation،
   payout و attempt فقط پذیرش درخواست است، نه واریز موفق.

`FAILED_PRECONDITION` توقف و بررسی است، نه انتخاب دوبارهٔ مقصد؛ علت
خاص را نباید از متن خطا استنباط کرد. در خطای مبهم انتقال، هر retry فقط با
همان شناسه و بدنه مجاز است. دامنهٔ یکتایی و منبع مرجع موقعیت موجود باید
پیش از اتصال بازیابی سرتاسری مشخص باشد.

ارسال تعهد و تسویهٔ بدون شعبه هنوز فعال نیست. بستهٔ قراردادی FC
`2.2.0` فیلد `recognized_at = 3` با نوع `google.protobuf.Timestamp`
را به‌عنوان زمان ثبت‌شدهٔ مرجع تعهد، ثابت در اجرای اول و تکرار دقیق،
تأیید می‌کند. این فیلد با شماره و نوع مورد انتظار BNPL سازگار است.
Manifest بسته `PACKAGING_ONLY_NOT_PUBLISHED` است؛ پاسخ واقعی همان
نسخه روی LAN، از جمله ثابت ماندن زمان در replay، هنوز با BNPL تأیید نشده است.
ساعت BNPL، زمان دریافت پاسخ یا زمان فعال‌سازی Position جای آن نیست.
برای تست مشترک تسویه، تنظیم provider و مجوزهای عملیات نوشتنی هنوز باید تأیید شوند.
در ۲۰۲۶-۱۲-۲۱، استعلام صرفاً خواندنی از ماشین BNPL روی
`192.168.1.102:9092` با نام TLS `financial-core-service` و گواهی workload
`bnpl-service` پاسخ `ready` داد. این نتیجه نه ثبت تعهد است و نه تأیید اجرای واریز.

## FC-001: Option A و کمیسیون فروشنده

**فاز ۵، P5-04:** برای آغاز عملیات مالی جدید، BNPL باید قابلیت کمیسیون را از روی Quote ثابت همان قرارداد پیش از ایجاد تعهد وصول، پرداخت یا Entitlement کنترل کند. Option A و مبنای مبلغ قبلی تغییر نمی‌کنند. از Financial Core تأیید کتبی برای قابلیت، هویت‌های ثابت، وضعیت عملیات مبهم/قبلاً آغازشده، رسید قطعی و مسیر تطبیق لازم است. این قرارداد و آزمون مشترک باز و مانع انتشارند؛ Cancellation و Refund همچنان Deferred هستند.

**فاز:** ۴، P4-01/P4-02 · **اولویت:** حیاتی · **وضعیت:** `awaiting_confirmation` · **مانع Production:** برای کمیسیون غیرصفر و تسویه بله.

- **نیاز و قرارداد فعلی:** تأیید شود `merchant_payable_amount_minor` برابر Gross و `merchant_transaction_fee_amount_minor` مستقل است. BNPL کمیسیون روی کل خرید، شامل Upfront، را تثبیت می‌کند؛ Customer Financing Fee جداست و وارد حق فروشنده/مواجهه اعتباری نمی‌شود. شرح موجود: [قرارداد تسویه](../../integration/financial-core/merchant-settlement-contract.md) و [تعهد فروشنده](../../../proto/financial/merchantentitlement/v1/merchant_entitlement.proto).
- **نمونه و تصمیم:** Gross برابر ۱۰۰٬۰۰۰، نقد ۲۰٬۰۰۰، اصل تأمین ۸۰٬۰۰۰، کمیسیون ۱۰٬۰۰۰ و Net برابر ۹۰٬۰۰۰. FC باید Net را بدون کسر دوبارهٔ کمیسیون بپردازد.
- **خطا و تکرار:** هم‌هویتی Source و تکرار همان شرایط اقتصادی باید همان ثبت را برگرداند؛ مغایرت مبلغ، ارز یا fee با Source ثابت Conflict است. timeout اثبات رد نیست.
- **رفتار تا تأیید و پذیرش:** Quote صریح صفر یا غیرصفر با Policy واقعی تثبیت می‌شود؛ مانع ارسال fee غیرصفر نباید آن را صفر کند. تیم FC مثال بالا را در محیط مشترک اجرا کند و با شواهد Ledger نشان دهد کمیسیون فقط یک بار کسر شده است.

<a id="fc-002"></a>

## FC-002: زمان قطعی شناخت تعهد

**فاز:** ۴، P4-03 · **اولویت:** حیاتی · **وضعیت:** `proposed` · **مانع Production:** برای Merchant Funding بدون پیش‌پرداخت بله.

- **نیاز و قرارداد فعلی:** پاسخ پایهٔ `RecordMerchantEntitlement` شناسهٔ تعهد و `reused_idempotent_result` دارد. BNPL برای خرید بدون پیش‌پرداخت به زمان اولین ثبت واقعی تعهد نیاز دارد؛ در خرید با پرداخت اولیه، `PaidAt` معتبر همچنان مبنای فعال‌سازی است.
- **پیشنهاد:** در [Proto محلی](../../../proto/financial/merchantentitlement/v1/merchant_entitlement.proto) فیلد افزایشی `google.protobuf.Timestamp recognized_at = 3;`؛ مثلاً پاسخ JSON متناظر `{"merchant_entitlement_id":"ent-01","reused_idempotent_result":true,"recognized_at":"2026-11-21T20:29:00Z"}`. مقدار با همان `BusinessSourceReference` و ثبت اقتصادی ثابت، در نخستین پاسخ و تمام replayها یکسان باشد. زمان دریافت پاسخ یا اجرای retry معتبر نیست.
- **خطا و تکرار:** timestamp غایب، نامعتبر یا متناقض نباید با ساعت BNPL جانشین شود؛ مسیر بدون پیش‌پرداخت pending/reconciliation می‌ماند. نسخهٔ جدید پس از هماهنگی و با آزمون wire یکپارچه فعال شود.
- **پذیرش:** عمداً پاسخ اولین ثبت در حوالی مرز ماه/سال شمسی از دست برود؛ retry پس از مرز باید همان ID و timestamp را بدهد و برنامهٔ بازپرداخت و تسویه با همان تاریخ محلی `Asia/Tehran` ساخته شود. تاریخ قبلاً ثبت‌شده بازنویسی نشود.

<a id="fc-003"></a>

## FC-003: اجرای دستور تسویه

**فاز:** ۴، P4-04/P4-05 · **اولویت:** حیاتی · **وضعیت:** `proposed` · **مانع Production:** برای payout واقعی بله.

- **قرارداد و درخواست:** [Proto محلی پیشنهادی](../../../proto/financial/merchantsettlement/v1/merchant_settlement.proto) شامل `ExecuteMerchantSettlement` است. مثال مفهومی:
  `{"source":{"type":"merchant_settlement_installment","id":"<installment-id>"},"idempotency_key":"<stable-instruction-key>","merchant_id":"<external-merchant-id>","merchant_entitlement_id":"ent-01","currency":"IRR","net_amount_minor":90000,"due_at":"2026-12-01T04:30:00Z"}`.
- **پاسخ پیشنهادی:** `{"settlement_instruction_id":"si-01","settlement_attempt_id":"sa-01","accepted":true,"reused_idempotent_result":false}`. تعریف طرف مقابل برای وضعیت `accepted=false` و اعتبار قطعی/اختیاری Attempt باید مشخص شود. `due_at` زمان برنامه است، نه مدرک پرداخت.
- **تکرار و خطا:** Scope یکتایی کلید، مدت نگهداری، نتیجهٔ درخواست هم‌هویت در وضعیت in-flight، پاسخ `ALREADY_EXISTS` برای Fingerprint متناقض، و `FAILED_PRECONDITION` برای حالت‌های غیراجرایی صریح شوند. Claim worker و renewal کلید مالی تازه نمی‌سازند. پس از timeout، ارسال/بازپرداخت بر پایهٔ حدس انجام نمی‌شود؛ Lookup همان کلید لازم است.
- **رفتار و پذیرش:** قابلیت منتشرنشده اجرای موفق نمی‌سازد. دو replica، restart و پاسخ گم‌شده باید حداکثر یک پرداخت واقعی برای یک محتوا و یک کلید ایجاد کنند. کلید ثابت با Net یا Currency متفاوت باید رد شود.

- **تکمیل بازبینی P4-R01:** بین ثبت پایدار دستور و اولین RPC ممکن است فرایند متوقف شود. برای بازیابی، FC باید یکی از دو قرارداد را کتبی تأیید کند: (۱) ارسال دوبارهٔ دقیق همان دستور با همان کلید و fingerprint در تمام بازهٔ بازیابی بدون اثر اقتصادی دوم، یا (۲) پاسخ منفی قطعی و معتبر که ثابت کند دستور پیش‌تر پذیرفته نشده و اجرای دیررس آن ممکن نیست. `NotFound` عادی، نتیجهٔ نامعلوم، timeout یا Lookup ناموجود هیچ‌کدام این مدرک نیستند. پیش‌فرض BNPL بدون قرارداد تأییدشده: تطبیق، backoff و ارجاع عملیاتی؛ نه ساخت کلید جدید و نه پرداخت مجدد به‌اتکای حدس. معیار پذیرش مشترک: توقف پیش از اولین RPC، توقف پس از پذیرش و پیش از ACK، retry هم‌زمان دو کارگر و پاسخ دیررس؛ حداکثر یک اثر مالی و بدون گم‌شدن تعهد.

<a id="fc-004"></a>

## FC-004: نتیجهٔ قطعی، هویت و Finality تسویه

**فاز:** ۴، P4-04/P4-08/P4-09 · **اولویت:** حیاتی · **وضعیت:** `proposed` · **مانع Production:** برای بستن دستور و صدور Attempt جایگزین بله.

- **درخواست:** `GetMerchantSettlement` با `settlement_instruction_id` یا `idempotency_key` همان دستور. نمونه پاسخ پیشنهادی معنی‌دار:
  `{"settlement_instruction_id":"si-01","settlement_attempt_id":"sa-01","idempotency_key":"<stable-instruction-key>","source":{"type":"merchant_settlement_installment","id":"<installment-id>"},"merchant_id":"<external-merchant-id>","merchant_entitlement_id":"ent-01","status":"succeeded","currency":"IRR","net_amount_minor":90000,"occurred_at":"2026-12-01T04:31:00Z","settled_at":"2026-12-01T04:31:00Z"}`.
- **تفاوت با نسخهٔ قبل:** پیش‌نویس پایهٔ پاسخ تا `currency = 7` بود. Proto محلی فاز ۴ فیلدهای `idempotency_key = 8`، `source = 9`، `merchant_id = 10`، `merchant_entitlement_id = 11`، `occurred_at = 12` و `definitively_not_settled = 13` را به‌عنوان پیشنهاد افزایشی دارد؛ نسخهٔ منتشرشدهٔ FC تأیید نشده است.
- **تصمیم طرف مقابل:** هویت/Source باید از دستور ذخیره‌شده بازگردد و از پارامتر Lookup ساخته نشود. هویت Attemptهای متعدد، پاسخ قدیمی، نهایی‌بودن `failed` و `canceled`، و معنی `definitively_not_settled` روشن شود؛ true یعنی این دستور اکنون و در آینده پول منتقل نمی‌کند. اگر نسخه یا شماره ترتیبی نتیجه لازم است، باید در قرارداد مشترک مشخص شود.
- **تکرار و خطا:** مبلغ برابر به‌تنهایی کافی نیست. هویت/ارز/زمان نامعتبر یا وضعیت ناشناخته unresolved و قابل بررسی می‌ماند، نه Failure مالی. تأخیر معتبر از همان دستور تحت قفل و اعتبارسنجی اعمال می‌شود. بدون تضمین صریح عدم پرداخت و قرارداد جایگزینی، دستور جدید با کلید تازه برای همان بدهی صادر نشود.
- **پذیرش:** آزمون پرتعداد نتایج pending بدون starvation، موفقیت دیررس و replay، اختلاف هویت با مبلغ مساوی، Attempt قدیمی، نتیجه خارج از ترتیب، و قطع پاسخ در محیط مشترک. مرجع: [Proto](../../../proto/financial/merchantsettlement/v1/merchant_settlement.proto) و [کارگر تسویه](../../../pkg/core/usecase/merchantsettlementuc/process.go).

- **تکمیل بازبینی P4-R01/P4-R03:** برای هر قابلیت Lookup مشخص کنید دامنه و مدت اعتبار پاسخ منفی چیست و آیا پیام دیررس می‌تواند بعد از آن معتبر شود. تکنیک تطبیق محلی هرگز از فقدان پاسخ، نتیجهٔ مالی قطعی نمی‌سازد. شکست قطعی یک دستور لزوماً بدهی فروشنده را از بین نمی‌برد؛ وضعیت و مدرک دستور باید جدا از ماندهٔ تعهد گزارش شود.

<a id="fc-005"></a>

## FC-005: Adjust، Recovery و وضعیت اجرای آن

**فاز:** ۴، P4-06/P4-07/P4-09 · **اولویت:** حیاتی · **وضعیت:** `proposed` · **مانع Production:** برای ارسال و بستن بازیابی واقعی بله.

**دامنهٔ کاهش‌یافته: Deferred.** ارسال Recovery جدید غیرفعال؛ مشاهدهٔ نتیجهٔ عملیات قبلاً Claim‌شده حفظ می‌شود. این قرارداد پیش‌نیاز فعال‌سازی Recovery است و جایگزین گیت‌های تسویهٔ عادی نیست.

- **قرارداد فعلی محلی:** `AdjustMerchantSettlement` در [Proto](../../../proto/financial/merchantsettlement/v1/merchant_settlement.proto)، با `source`، `idempotency_key`، شناسه خارجی فروشنده و entitlement، `currency`، `recoverable_amount_minor` و `reason_code`. مثال: پرداخت قبلی ۹۰٬۰۰۰، Net اصلاح‌شده ۸۰٬۰۰۰ و Recovery قبلی صفر ⇒ دستور با delta برابر ۱۰٬۰۰۰. پاسخ `{"settlement_adjustment_id":"adj-01","accepted":true,"reused_idempotent_result":false}` خاتمهٔ مالی نیست.
- **تصمیم پیشنهادی:** Port پیشنهادی محلی [GetRecoveryStatus](../../../pkg/core/external/merchantsettlement/recovery.go) با Adjustment ID یا کلید ثابت، و نتیجه شامل Status، Adjustment ID، کلید، Source type/id، فروشنده خارجی، entitlement، Currency، RecoverableAmountMinor، ResultRef و OccurredAt. RPC نهایی و Schema آن باید با FC مشترک شود؛ پیاده‌سازی فعلی برای خواندن وضعیت معتبر ErrNotSupported می‌دهد. مثال مفهومی نتیجه: `{"settlement_adjustment_id":"adj-01","status":"succeeded","recoverable_amount_minor":10000,"currency":"IRR","result_ref":"res-01","occurred_at":"2026-12-02T09:00:00Z"}` به همراه هویت‌های بالا.
- **تکرار و خطا:** اعتبار `Accepted`، تعارض `reason_code`/payload، retry با همان هویت پس از timeout و عدم ایجاد clawback دوباره توافق شوند. دستور نامعین حل‌نشده باقی می‌ماند. Cross-purchase clawback و تغییر خودکار principal/fee مشتری خارج از این قرارداد هستند.
- **رفتار و پذیرش:** دستور و ماندهٔ بازیابی محلی تعهد پیگیری‌اند. پس از restart/timeout (قبل یا بعد از پذیرش)، Adjustment ID تطبیق داده شود و یک Recovery واقعی رخ دهد. تکلیف cancellation، late payout، و پوشش FC cancellation در [FC-008](#fc-008) است.

- **تکمیل بازبینی P4-R05:** تعیین کنید recovery مستقل و Cancellation/Reversal برای یک payout تا چه حد هم‌پوشان‌اند، پاسخ نهایی FC چه مقدار را واقعاً برگردانده و مدرک کدام دستور مرجع است. بدون این قرارداد، نتیجهٔ pending/accepted/نامعلوم مجوز دستور جبرانی مستقل نیست. BNPL باید نتیجهٔ قطعی دیررس را ثبت کند، بدون اینکه صرف دریافت نتیجه، دستور اقتصادی جدیدی بسازد. معیار پذیرش: Refund و Recovery تکراری، timeout پس از پذیرش، لغو هم‌زمان، و تطبیق نتیجهٔ دیررس با مبلغ، ارز و هویت همان دستور.

<a id="fc-006"></a>

## FC-006: رویداد قطعی Refund و ترتیب اقتصادی

**فاز:** ۴، P4-07/P4-10 · **اولویت:** حیاتی · **وضعیت:** `proposed` · **مانع Production:** برای Refund خودکار بله.

**دامنهٔ کاهش‌یافته: Deferred.** Refund مستقل و اتصال جدید رویداد فعال نشوند؛ ثبت وقایع قطعی قبلاً دریافت‌شده حفظ شود. سیاست و ACL تولیدکننده هنوز تأیید نشده‌اند.

- **قرارداد فعلی:** نتیجهٔ پرداخت/بازپرداخت اقساط در BNPL موجود است؛ قرارداد منتشرشدهٔ ثبت Refund خرید و تسویهٔ فروشنده در پوشش این بررسی تأیید نشد. درخواست اولیهٔ Merchant یا تغییر وضعیت UI منبع حقیقت نیست.
- **پیشنهاد:** رویداد خصوصی و نسخه‌دار از FC با شناسه پایدار پیام و Refund، Source/Contract و فروشندهٔ خارجی، Currency، Remaining Gross تجمعی، زمان وقوع و revision قرارداد. نمونهٔ زیر شکل مورد انتظار [مصرف‌کنندهٔ محلی](../../../pkg/adapter/infrastructure/messaging/consumers/merchantrefund/handler.go) است، نه قرارداد منتشرشدهٔ FC. نام topic در تنظیمات محلی `merchant_refund_results`، ACL محدود به هویت تولیدکننده FC، و مفاد مربوط به ترتیب و بازیافت شکاف‌ها باید مشترک شوند. فیلد `source_service` در payload جای ACL را نمی‌گیرد. Gross اولیه از قرارداد محلی کنترل می‌شود؛ نیاز به correlation اضافی entitlement یا Gross پیش از Refund در قرارداد باز است.

```json
{
  "event_id": "evt-01",
  "event_type": "merchant_refund_result",
  "event_version": "1",
  "source_service": "financial-core",
  "correlation_id": "corr-01",
  "occurred_at": "2026-12-02T08:45:00Z",
  "data": {
    "status": "succeeded",
    "source_type": "bnpl_contract",
    "source_id": "00000000-0000-4000-8000-000000000001",
    "refund_id": "ref-01",
    "financial_refund_ref": "fc-ref-01",
    "external_merchant_id": "00000000-0000-4000-8000-000000000002",
    "currency": "IRR",
    "remaining_gross_amount_minor": 88889,
    "revision": 1,
    "reason_code": "customer_return"
  }
}
```

- **تکرار و خطا:** یک Refund در هر بار ارسال با payload و ترتیب ثابت؛ تغییر همان ID هشداری قابل بررسی. شکاف ترتیب و هم‌زمانی با in-flight payout باید deferred/reconciliation باشد و رویداد گم نشود. تأیید HTTP یا پیام Merchant جای گواه FC را نمی‌گیرد.
- **رفتار و پذیرش:** بدون منبع مورد توافق مسیر ورودی Production فعال نشود. پرداخت خرید، Refund و Recovery با بازگشت نامرتب، تکرار پس از restart، فروشنده/ارز اشتباه، چند Refund تجمعی و Settlement هم‌زمان در محیط مشترک آزمایش شود. تخصیص Refund مشتری بین principal و fee نیازمند تصمیم جداگانه است. مرجع [Integration checklist](../../integration/external-services-checklist.md) و [کاربرد BNPL](../../../pkg/core/usecase/merchantsettlementuc/refund.go).

<a id="fc-007"></a>

## FC-007: BusinessPartner payer و پرداخت اقساط

**فاز:** ۲/۴ · **اولویت:** بالا · **وضعیت:** `awaiting_confirmation` · **مانع Production:** فقط تأمین پرداخت سازمانی.

- **قرارداد فعلی و پیشنهاد:** مشتری بدهکار CRS باقی می‌ماند؛ `payer_type=business_partner` به external organization ID نگاشت شود، نه actor یا شناسه داخلی partner. در [قرارداد پیشنهادی payer/debtor](../../integration/financial-core/payer-debtor-contract.md) فیلد `payer_business_partner_external_org_id` برای CollectionPayment و شاخهٔ payer متناظر برای Checkout معرفی شده‌اند. مثال مفهومی: `{"payer_type":"business_partner","payer_business_partner_external_org_id":"<identity-org-id>","debtor_external_customer_id":"<crs-customer-id>"}`. Batch allocation و دستورهای authoritative repayment هم نیاز به تأیید مستقل دارند.
- **خطا و تکرار:** مالکیت obligation با تغییر payer عوض نمی‌شود؛ authority و رابطه تاریخی سازمان بررسی شوند. Gate غیرآماده باید پیش از RPC و بدون ایجاد Attempt یتیم عمل کند؛ پرداخت شخصی معتبر و servicing قبلی نباید متوقف شود.
- **پذیرش و رفتار:** به جریان واقعی FC دسترسی داده و آزمون payer سازمانی، debtor مشتری، actor مستقل، تکرار، Conflict شناسه و Posted معتبر اجرا شود. امروز fallback به پرداخت از کیف پول شخصی برای اسناد سازمانی مجاز نیست. مرجع اصلاح Attempt یتیم: [ممیزی مالی فاز ۴](../../delivery/phase-4-final-audit-financial.md).

<a id="fc-008"></a>

## FC-008: Cancellation و Entitlement Reversal

**فاز:** ۴/۵ · **اولویت:** حیاتی · **وضعیت:** `awaiting_confirmation` · **مانع Production:** برای قطعیت برگشت تعهد و تسویه دیررس بله.

**دامنهٔ کاهش‌یافته: Deferred.** شروع لغو و Entitlement Reversal فعال نیستند. بازگشایی مشروط به قرارداد معتبر، پوشش مالی و بازبینی P4-R04 تا P4-R08 است.

- **قرارداد و سؤال:** [Proto Entitlement](../../../proto/financial/merchantentitlement/v1/merchant_entitlement.proto) دارای `ReverseMerchantEntitlement` است؛ باید روشن شود cancellation فعلی چه چیزی را خودکار برمی‌گرداند و چه زمانی Reversal مستقل لازم است. نمونهٔ مفهومی: `{"merchant_entitlement_id":"ent-01","source":{"type":"bnpl_contract","id":"<contract-id>"},"economics":{"currency":"IRR","reversed_merchant_payable_amount_minor":100000,"reversed_merchant_transaction_fee_amount_minor":10000}}`.
- **خطا و تکرار:** با ابهام timeout درخواست اصلاحی مستقل تکراری صادر نشود. پذیرش transport یا cancel محلی به معنی برگشت وجه نیست؛ برای Late Settlement Success مبلغ و سابقهٔ دستور باقی می‌ماند. نیاز بازیابیِ پرداختِ بعد از لغو به‌عنوان ManualReview ماندگار ثبت می‌شود و بدون تعیین رابطه با reversal/cancellation در FC به‌صورت خودکار dispatch نمی‌شود؛ نمونهٔ هویت محلی: `late_settlement:<installment-id>`.
- **رفتار و پذیرش:** مرجع [قرارداد تسویه](../../integration/financial-core/merchant-settlement-contract.md). قرارداد مشترک مشخص کند چه کسی اختیار درخواست دارد، کدام شناسه به عنوان کلید ماندگار استفاده می‌شود، و چه نتیجه‌ای هم به entitlement و هم به پرداخت اصلی مربوط است. سناریوی cancellation و payout دیررس، با/بدون Recovery قبلی، نباید دو بار مبلغ را برگشت بزند.

- **تکمیل بازبینی P4-R04/P4-R05:** لغو تجاری، موفقیت ثبت‌شدهٔ payout، Refund قطعی و نتیجهٔ Recovery چهار واقعیت جداگانه‌اند. خواهشمندیم روشن شود لغو یا reversal چه مبالغی را پوشش می‌دهد و چطور به payout/recovery قبلی ارجاع می‌دهد. معیار مشترک: پس از پرداخت کامل فروشنده، لغو معتبر و Refund دیررس سابقهٔ پرداخت را بازنویسی نکنند؛ Recovery محتمل هم‌زمان تا رفع ابهام عملیاتی نباید دستور دوم بسازد. وضعیت قرارداد همکاری همچنان منتظر تأیید است.

<a id="fc-009"></a>

## FC-009: Payment Result، Posted Evidence و عملیات

**فاز:** ۲/۴، وابستگی مشترک Checkout/Payment Link · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای جریان پول واقعی بله.

- **قرارداد فعلی:** [Checkout Payment Proto](../../../proto/financial/payment/v1/checkout_payment.proto) و [CollectionPayment Proto](../../../proto/financial/collectionpayment/v1/collection_payment.proto)، مصرف نتیجه/تطبیق و نگهداری Attempt در BNPL. topic، mTLS/SPIFFE و ACL نسخهٔ مشترک محیط هدف از تیم‌های FC و زیرساخت لازم است. نمونهٔ مفهومی: `payment_intent_id + status + amount_minor + currency + paid_at` از منبع معتبر، همراه با شناسه پایدار نتیجه.
- **خطا و تکرار:** Web return فقط UX است. دریافت دوباره نتیجه یا Poll هم‌زمان با event نباید exposure، Ledger یا وضعیت پرداخت را دوباره تغییر دهد. اگر شناسه یا مبلغ معتبر نیست یا فقط ACK داریم، auto-complete نشود.
- **رفتار و پذیرش:** در محیط مشترک پرداخت واقعی کنترل‌شده، timeout، late success، لغو، پرداخت اقساط و پوشش reconciliation با مقایسه Ledger FC و وضعیت BNPL اجرا شود. [چک‌لیست مرحله‌های ۱–۶](../../integration/external-services-checklist.md) تاریخچهٔ قبلی را نگه می‌دارد.

**فاز ۶، مسئول مشترک FC/BNPL:** در Payment Link با پیش‌پرداخت، همان Attempt پس از ذخیرهٔ Contract و پیوند Checkout با آن ارسال می‌شود. بدون پیش‌پرداخت، ثبت تعهد Merchant بدون دریافتی نقدی و زمان قطعی شناخت طبق [FC-002](#fc-002) لازم است. قابلیت مالی و کمیسیون ثابت [FC-001](#fc-001) قبل از عملیات تازه کنترل می‌شوند. مبلغ Gross و fee مستقل فروشنده را دوباره محاسبه یا دوباره کسر نکنید. Return مرورگر یا ACK مجوز فعال‌سازی/صدور دوباره نیست. پس از نتیجهٔ مرجع، Payment Link خودکار تکمیل می‌شود و رویداد از Outbox است؛ Online/POS همچنان Verify می‌خواهد.

**پذیرش باقی‌مانده:** هر دو طرح با دادهٔ کنترل‌شده، late success پس از revoke/rotation یا تعلیق Outlet، replay هم‌هویت بعد از timeout/restart، تطبیق مبلغ/ارز و `paid_at` / `recognized_at`، سپس بازپرداخت و تسویهٔ همان تعهد. هیچ API مالی تازه برای Cancellation، Refund یا Recovery مستقل مفروض نیست. [مسیر رابط](../frontend/README.md#frontend-001) و [پایش عملیات](../bnpl-operations/README.md#bnpl-ops-004). وضعیت `integration_pending` و مانع عرضهٔ جریان واقعی پابرجاست؛ تأیید FC ثبت نشده.

**شاهد محلی جدید:** چهار سناریوی موفقیت، تکرار نتیجهٔ موفق، شکست پس از موفقیت و موفقیت به‌موقع با تحویل دیررس، با PostgreSQL و بدل کنترل‌پذیر Financial Core پاس شدند. کمیسیون و تسویه از شرایط ذخیره‌شدهٔ همان قرارداد استفاده کردند. این شاهد جای پذیرش قرارداد wire و نتیجهٔ واقعی Financial Core را نمی‌گیرد.

**مرز Merchant Product Onboarding:** آمادگی تسویهٔ پذیرنده و مرجع مقصد
بانکی جدید هنوز نیازمند تأیید Merchant و طرف‌های ذی‌ربط است. وضعیت محلی
Participation یا ACTIVE تجاری جای شاهد معتبر این آمادگی نیست. این بازبینی
تغییری در قراردادهای فعلی Financial Core، Finality، بازپرداخت یا reconciliation
تعهد معتبر پیشین تعریف نمی‌کند. تا تعیین و پذیرش مرجع، آمادگی مالی مدل جدید
برای Production تأیید نشده است. [MERCHANT-003](../merchant/README.md#merchant-003).

### مرز مرحلهٔ سوم Merchant Reference

Proto رسمی Merchant و Outlet اثبات آمادگی تسویه، مقصد بانکی، نتیجهٔ Payout یا دسترسی تولیدی Financial Core نیست. گیت‌های این قابلیت‌ها بدون قرارداد مالک و شواهد آزمون زنده بسته نمی‌شوند. [رجیستر Merchant](../merchant/reference-v1-contract-register.md).

### پیگیری FC-009 پس از بازبینی داخلی

تغییر انتساب حقوقی جلوی تعهد تازهٔ فاقد شاهد را می‌گیرد؛ پرداخت قطعی، بازپرداخت و تسویهٔ تعهدهای قبلی کماکان روی همان شواهد تاریخی پردازش می‌شوند. Settlement Readiness و Payout Destination تأیید نشده‌اند؛ این بازبینی قرارداد تازه‌ای برای Financial Core نمی‌سازد.
