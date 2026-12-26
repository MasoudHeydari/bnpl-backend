# فاز ۴ — کمیسیون پذیرنده، کارمزد مشتری و تسویه

**فاز ۴: APPROVED IN REDUCED SCOPE.** خرید، کمیسیون، کارمزد تأمین مالی و تسویهٔ عادی در دامنه‌اند. قراردادها و آزمون واقعی Financial Core همچنان شرط انتشارند. شروع لغو قرارداد فعال، Refund مستقل، ارسال Recovery جدید و برگشت تعهد به تعویق افتاده‌اند. نتایج تاریخی معتبر و تکرار دقیق لغوهای قبلی برقرارند. کارگر تسویه پرداخت عادی و نتایج قبلی را پردازش می‌کند، اما Recovery را فقط برای عملیات قبلاً Claim‌شده تطبیق می‌دهد. شرح قابلیت‌های معوق در ادامه، سابقهٔ طراحی است نه قابلیت فعال. [تصمیم نهایی فاز ۴](../delivery/phase-4-independent-review.fa.md#تصمیم-نهایی-دامنه).

خلاصه فارسی تصمیم‌های قفل‌شده. متن انگلیسی کامل و قراردادها:
[`fees-and-settlement.md`](fees-and-settlement.md)،
[`merchant-settlement-contract.md`](../integration/financial-core/merchant-settlement-contract.md).

## استقلال مفاهیم

| موضوع | پرداخت‌کننده | مبنا | Policy |
| --- | --- | --- | --- |
| کمیسیون پذیرنده | پذیرنده → BNPL | **کل مبلغ خرید** (شامل Upfront) | `merchant_commission` |
| کارمزد قسط مشتری | مشتری → BNPL | **فقط اصل تأمین‌مالی‌شده همان قسط** | `customer_financing_fee` |
| تسویه پذیرنده | برنامه BNPL → اجرای FC | **خالص** = خرید − کمیسیون | `merchant_settlement` |

کانال‌ها در کد: `online`، `pos` (معادل in_person محصول)، `payment_link`.

کارمزد مشتری نباید اعتبار یا entitlement پذیرنده را افزایش دهد.
کمیسیون پذیرنده وارد مطالبات مشتری نمی‌شود.

## Option A (قرارداد پیشنهادی به FC)

- `merchant_payable_amount_minor` = ناخالص خرید
- `merchant_transaction_fee_amount_minor` = کمیسیون
- خالص تسویه = ناخالص − کمیسیون

FC هنگام اجرای Settlement نباید دوباره از مبلغ خالص کمیسیون کم کند.
ثبت حسابداری کمیسیون در Ledger با Financial Core است.

**Gate تولید:** تا تأیید Option A، ارسال کمیسیون غیرصفر به آداپتور زنده
مسدود است. این محدودیت نرخ و Quote تثبیت‌شده را تغییر نمی‌دهد. کمیسیون صفر
فقط با Policy صریح و معتبر محاسبه و مانند سایر Quoteها ثبت می‌شود.

## مبنای تاریخ تسویه

مبنای محاسبه: `PaidAt` معتبر از FC در خرید دارای پرداخت اولیه، و `recognized_at` ثابت از FC در خرید بدون پرداخت اولیه. نبود زمان معتبر خرید بدون پرداخت اولیه، نتیجه را حل‌نشده نگه می‌دارد.

- ایجاد Checkout یا Contract در `payment_pending` مبنا نیست.
- زمان Retry، دریافت Kafka، یا ثبت دیرهنگام Event تاریخ خرید را عوض نمی‌کند.
- تاریخ مؤثر پایدار و قابل بازیابی است (`activation_recognized_at`).
- تقویم شمسی با `pkg/core/calendar/jalali` و Clock، مکان `Asia/Tehran`.
- مثال: خرید موفق در هر روز آبان → با Policy فعلی سررسید پنجم آذر.

Settlement تا تحقق شروط معتبر تکمیل خرید و پذیرندگی اجرا نمی‌شود.

## تعطیلات رسمی

فعلاً دخالت ندارند. اگر پنجم ماه تعطیل باشد همان پنجم سررسید می‌ماند؛
Task در همان موعد شروع می‌کند و در صورت ناتوانی FC طبق Lifecycle/Retry ادامه
می‌دهد. تاریخ سررسید ≠ تاریخ اجرای واقعی پرداخت.

Policy برای آینده می‌تواند `business_day_adjustment` بگیرد
(`none` | `next` | `previous`)؛ فقط رفتار `none` پیاده شده است.

## جداول

- `merchant_commission_quotes` برای شرایط و شواهد تثبیت‌شده
- `merchant_commissions`
- `merchant_settlement_plans`
- `merchant_settlement_installments`

کارمزد مشتری روی `installment_charges` با نوع `bnpl_fee` می‌ماند.
جدول اختصاصی تنظیمات هر Policy ساخته نشده است.

## Lifecycle

1. در Decision، کارمزد مشتری روی پیش‌نویس هر قسط ثبت می‌شود.
2. هم‌زمان با ایجاد Contract، کمیسیون و قواعد زمان‌بندی تسویه، با مرجع
   Agreement و نسخهٔ Policy، تثبیت می‌شوند. نبود Policy معتبر مانع ثبت است.
3. پس از تأیید مالی، تاریخ سررسیدها از زمان معتبر و قواعد تثبیت‌شده محاسبه
   می‌شود؛ Policy جاری دوباره انتخاب نمی‌شود. سهم صفر به FC ارسال نمی‌شود.
4. Worker پیش از تماس مالی، هویت و مبلغ دستور را تثبیت می‌کند. Claim با
   نسل مستقل و Reconciliation با موعد جدا کنترل می‌شوند. پذیرش درخواست،
   Timeout یا وضعیت نامشخص به معنی پرداخت موفق نیست.
5. اصلاح ناشی از Refund با سابقهٔ پایدار و نرخ اولیه ثبت می‌شود؛ نتیجهٔ
   قطعی Recovery به شواهد authoritative همان دستور وابسته است.

[موارد نیازمند هماهنگی Financial Core](../coordination/financial-core/README.md)
جدا از شواهد آزمون داخلی است. قرارداد پیشنهادی به معنی پشتیبانی عملیاتی نیست.

## Cancellation و Refund

اصل: برنامه اولیه و تاریخچه مالی بازنویسی یا حذف نمی‌شوند.

**لغو قبل از تسویه:** اگر Execution موفق/نامشخص نباشد، Entitlement مطابق FC
اصلاح/Reverse می‌شود؛ Plan و اقساط پرداخت‌نشده لغو می‌شوند؛ تاریخچه حفظ
می‌شود؛ دستور تسویه جدید صادر نمی‌شود.

**Refund جزئی قبل از تسویه کامل:** مبلغ ناخالص باقی‌مانده؛ کمیسیون با
**نرخ اولیه** روی مبلغ باقی‌مانده (تجمعی برای جلوگیری از Rounding بیش‌ازحد)؛
تعهدات پرداخت‌نشده Adjust می‌شوند؛ مبالغ اولیه قابل بازیابی‌اند.

**Refund بعد از تسویه جزئی/کامل:** Installment موفق به unpaid برنمی‌گردد و
مبلغ تاریخی‌اش عوض نمی‌شود. اگر پرداخت قبلی از خالص اصلاح‌شده بیشتر باشد،
تعهد Recoverable ثبت می‌شود؛ بازیابی واقعی با FC است. بدون قرارداد معتبر FC،
برداشت خودکار از پذیرنده یا کسر از تسویه‌های خریدهای دیگر انجام نمی‌شود.
BNPL Ledger موازی نمی‌سازد.

**عملیات در جریان:** دستور متعارض صادر نمی‌شود؛ ابتدا وضعیت authoritative
تعیین می‌شود؛ سپس Adjustment.

### چرخه مالی مشترک و بازیابی

- هر سه کانال POS، Website و Point از یک چرخه ثبت تعهد و تسویه استفاده می‌کنند. استعلام مقصد رسمی پیش از اولین ثبت تعهد انجام می‌شود و زوج شناسه و نسخه برای همان فروش ثابت می‌ماند. بازیابی هرگز مقصد جدید انتخاب نمی‌کند.
- FC از طریق `LookupSettlementPosition` با شناسهٔ Entitlement مرجع دامنه و نسخهٔ جاری Position است. فقط پاسخ معتبر نبود Position فعال اجازهٔ `ActivateNewPosition` می‌دهد، نه خطا یا نبود Receipt محلی. پس از پذیرش دستور فعال‌سازی، Lookup معتبر نسخهٔ جاری را تأیید می‌کند.
- قبل از ارسال `RequestSettlement`، اعتبار برنامه و مبلغ و Lease قسط تحت قفل دوباره بررسی می‌شود؛ Binding، Journal، Claim و وضعیت `sent` در یک تراکنش ثبت می‌شوند. هیچ RPC داخل تراکنش نیست. Retry صرفاً همان Request ID و payload قبلی، شامل Provider و مقصد است.
- پذیرش دستور صرفاً شامل allocation/payout/attempt است. نتیجه واریز با `GetSettlementPayoutStatus` خوانده می‌شود. وضعیت‌های UNKNOWN، FAILED، CANCELLED و REVERSED ظرفیت مصرف‌شده را آزاد نمی‌کنند؛ Refund نیز نمی‌تواند مبلغ سهم شکست‌خورده را به قسط بعد منتقل کند.
- نتیجه قدیمی، تکراری یا متناقض در تاریخچه نگهداری و بدون بازنویسی حقیقت معتبر بررسی می‌شود. نبود زمان معتبر با ساعت محلی جایگزین نمی‌شود. برگشت وجه سابقه واریز موفق را حذف نمی‌کند ولی از مبلغ پرداخت قطعی فعلی کم و بدهی تسویه‌نشده را قابل مشاهده می‌کند. بازبینی موفقیت با فاصله قابل تنظیم ادامه دارد و بازه پایان ساختگی نداریم.
- اگر تسویه ۱۰۰ میلیون ریالی پس از موفقیت معتبر برگشت بخورد و خالص خرید با Refund به ۸۰ میلیون برسد، پرداخت تاریخی ۱۰۰ میلیون، پرداخت مؤثر و مبلغ قابل بازیابی صفر، ظرفیت تخصیص‌یافته همچنان ۱۰۰ میلیون و تعهد باقی‌مانده ۸۰ میلیون ریال و نیازمند بررسی است. Refund کامل تعهد را صفر می‌کند. Recovery موفق قبلی جداگانه محاسبه می‌شود و در صورت برگشت پرداخت، اثر مالی آن از بین نمی‌رود.
- Refund فقط سهم‌های تخصیص‌نیافته و ارسال‌نشده را کاهش می‌دهد؛ هیچ سهم آینده برای جبران برگشت افزایش نمی‌یابد. دیتابیس برگشت موفقیت تاریخی را به نسخه تجاری همان لحظه منتسب می‌کند تا جمع مبالغ دقیقاً حفظ شود. وضعیت completed سابقه است و تعهد مؤثر و نیاز به بررسی در خروجی جاری مستقل نمایش داده می‌شود.
- Claim بازیابی تنها Lease است. پیش از ارسال احتمالی، تحت قفل Contract و Plan و پس از بررسی مجموع تعهدات بازیابی نسبت به اضافه‌پرداخت مؤثر، `dispatch_authorized_at` به‌صورت پایدار ثبت می‌شود. برگشت یا شواهد متعارض، Recovery ارسال‌نشده فاقد مبنا را متوقف می‌کند؛ شواهد بازیابی مجاز به ارسال و نتیجه مبهم/پذیرفته‌شده حفظ شده و فقط استعلام می‌شود. هیچ دستور جبرانی خودکاری ایجاد نمی‌شود. این تغییر در اسکیما اولیه منتشرنشده است و دیتابیس کاری را تغییر نمی‌دهد.
- در API، `allocated_amount_minor` تخصیص اثبات‌شده است؛ `allocation_uncertainty_amount_minor` تخصیص احتمالی بدون Receipt؛ و `unallocated_amount_minor` خالص ثابت اولیه منهای هر دو است، نه مجوز ارسال تازه. `outstanding_merchant_obligation_amount_minor` بدهی مؤثر با لحاظ بازیابی موفق و `residual_payable_amount_minor` بخش فاقد برنامه یا دستور در جریان است. `gross_overpayment_amount_minor` مبلغ اضافه‌پرداخت پیش از بازیابی و `effective_recoverable_amount_minor` مبلغ باقی‌مانده پس از بازیابی قطعی است.
- تسویه خالص صفر بدون RPC مالی تکمیل می‌شود. شرایط تجاری و سابقه Refund/Cancellation و Recovery مستقل از وضعیت جاری Payout حفظ می‌شوند؛ Worker خودکار دستور بازیابی فاقد قرارداد رسمی نمی‌فرستد.

مرجع جزئیات قرارداد، مرز تراکنش‌ها و تنظیمات: [چرخه مشترک مالی](../integration/financial-core/merchant-settlement-contract.md).

## کارمزد مشتری

- از `installment_charges` موجود.
- مبنا فقط Principal همان قسط؛ Upfront خارج از تأمین مالی مشمول نیست.
- نبود Policy کارمزد مشتری برای خرید جدید Fail Closed است؛ نرخ صفر فقط با Policy صریح. بازپرداخت از `installment_charges` ذخیره‌شده استفاده می‌کند.
- مستقل از کمیسیون پذیرنده؛ exposure و merchant entitlement را زیاد نمی‌کند.

## بازپرداخت BusinessPartner

- Debtor همچنان Customer؛ Payer خود BusinessPartner؛ Actor اپراتور سازمان.
- مشاهده و پرداخت تعهدات مرتبط با همان Partner.
- رابطه تاریخی Contract↔Partner↔Guarantee حفظ می‌شود؛ خاتمه عضویت/انقضای
  ضمانت مانع پرداخت تعهدات قبلی نیست و اعتبار منقضی را زنده نمی‌کند.
- از جریان Repayment و PaymentAttempt موجود استفاده می‌شود.
- تا پشتیبانی FC از `payer_type=business_partner`، تلاش پرداخت پس از ثبت
  Attempt با Fail Closed (بدون موفقیت مالی ساختگی) برمی‌گردد.

### API

| Method | Path | Permission |
| --- | --- | --- |
| GET | `/api/v1/admin/business/partners/{id}/obligations` | `bnpl:businesspartners:read:any` |
| GET | `/api/v1/business/partners/{id}/obligations` | `bnpl:obligations:read:businesspartner` |
| POST | `/api/v1/business/partners/{id}/contracts/{contract_id}/installments/{installment_id}/pay` | `bnpl:payments:start:businesspartner` |

لیست خالی → HTTP 200 با `[]`.

## API خواندن کمیسیون و تسویه

مجوز، برنامه، اقساط و خلاصهٔ Refund/Recovery در یک Snapshot خواندنی
خوانده می‌شوند. مبالغ اولیه در فیلدهای اصلی می‌مانند؛
`revised_financial_terms` ارقام اصلاح‌شده را جدا نشان می‌دهد و `recovery`
مبالغ درخواست‌شده، پذیرفته‌شده، موفق قطعی و مانده را تفکیک می‌کند.
مبلغ پذیرفته‌شده ممکن است شامل مبلغ موفق هم باشد و با آن جمع نمی‌شود.

| سطح | مسیر | Permission |
| --- | --- | --- |
| Admin | `GET .../admin/contracts/{id}/merchant-commission` | `bnpl:merchantcommissions:read:any` |
| Admin | `GET .../admin/contracts/{id}/merchant-settlement-plan` | `bnpl:merchantsettlements:read:any` |
| Merchant | `GET .../merchant/contracts/{id}/commission` | `bnpl:merchantcommissions:read:merchant` |
| Merchant | `GET .../merchant/contracts/{id}/settlement-plan` | `bnpl:merchantsettlements:read:merchant` |

خروجی پاسخ Plan مقدار `contract_status` و شیء `payout` را در همان snapshot
فقط‌خواندنی جداگانه ارائه می‌کند: پرداخت قطعی، مبلغ در نوبت، مبلغ دستورهای
نامعین و ماندهٔ قابل پرداخت خارج از این دو دسته. `status` همچنان وضعیت
برنامهٔ تسویه است. دستور بازیابی ثبت‌نشده برای ارسال، پرداخت درخواستی یا
پذیرفته‌شده نیست؛ پذیرش به‌تنهایی از ماندهٔ بازیابی کسر نمی‌شود.
هر قسط `payout_status`، زمان تغییر مرجع FC و `payout_needs_review` دارد. مبلغ پرداخت تاریخی، پرداخت قطعی فعلی، مبلغ برگشت‌خورده، مانده قابل پرداخت و Recoverable مؤثر در `payout` جدا هستند.

## Dynamic Policy

خانواده‌های `merchant_commission`، `customer_financing_fee`،
`merchant_settlement` در Registry تولید و Policy Maker ثبت شده‌اند.
تنظیمات هر Policy در JSON revision است؛ جدول DB جدا برای هر Policy نیست.

## خارج از محدوده

فاز ۵ بازطراحی Checkout؛ فاز ۶ Payment Link.
بدون دستور صریح وارد فاز پنجم نشوید.
