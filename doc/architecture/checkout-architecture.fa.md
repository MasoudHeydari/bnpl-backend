# معماری Checkout (فاز ۵) — خلاصه فارسی

> فاز ۶ برای لینک پرداخت مسیر ادامه با توکن خرید و احراز هویت افزوده است؛ OTP و تأیید پذیرنده در Online/POS برقرار است. [معماری لینک پرداخت](payment-link.fa.md).

**وضعیت:** پیاده‌سازی فاز ۵ **کامل (COMPLETE)** است.

نسخه انگلیسی: [`checkout-architecture.md`](checkout-architecture.md).  
Audit: [`checkout-phase5-audit.fa.md`](checkout-phase5-audit.fa.md).  
گزارش تحویل: [`../delivery/phase-5-checkout.fa.md`](../delivery/phase-5-checkout.fa.md).  
یکپارچه‌سازی پذیرنده: [`../integration/partner-checkout.md`](../integration/partner-checkout.md).

## Checkout لینک مشترک Point

لینک قابل استفاده برای چند طرح مستقل است. پس از ورود مشتری، Session مستقل به نسخهٔ لینک، مشتری، مبلغ، ارز و توضیح اختیاری محدود می‌شود. مشاهدهٔ گزینه‌ها Decision یا Contract نمی‌سازد. انتخاب با شناسهٔ نسخهٔ دقیق طرح و نسل ارزیابی تثبیت و فقط قبل از تعهد جایگزین می‌شود. Confirm و Recovery همان Decision، Contract، Annex و شرایط مالی را حفظ می‌کنند؛ توقف بعدی طرح شواهد تعهد قبلی را لغو نمی‌کند. رسید تکمیل خودکار با شناسهٔ فروش پذیرنده تطبیق دارد. [معماری لینک پرداخت](payment-link.fa.md).


## تصمیم‌های قفل‌شده (Q1–Q4)

| # | موضوع | پاسخ قفل |
| --- | --- | --- |
| Q1 | چند FinancingPlan برای یک CreditKind | **ج** — لیست مرتب `financing_plan_codes`؛ اولین Plan فعال و واجد شرایط |
| Q2 | مرجع گیت Merchant | **بله** — Eligibility فاز ۳؛ Toggle قدیمی حذف شد |
| Q3 | احراز هویت مشتری online/POS | **ب** — شماره + OTP؛ Login معمولی فقط برای `payment_link` (فاز ۶) |
| Q4 | منبع Channel و دامنه POS | **الف** — `channel` روی Terminal؛ POS داخل Checkout Session |

صدور و تکمیل خودکار `payment_link` در فاز ۶ پیاده‌سازی شده است؛ مسیر Point منتشرشده فعلاً Development است.

## جریان هدف

1. Partner Create با Terminal Auth؛ `purchase_channel` از کانال ترمینال
   (`online`|`pos`)؛ BNPL نگاشت POS/GPS را از Outlet احرازشده در سرور می‌خواند؛ `external_pos_gps_id` فیلد بدنه Partner Create نیست.
2. PUT پذیرنده فقط **PreferredCreditKind** (پیش‌فرض UI) — بدون Decision/Offer.
3. مشتری در Hosted Checkout احراز هویت می‌شود (شماره + OTP برای online/POS).
4. GET گزینه‌های CreditKind را با مبلغ باقی‌مانده/spendable نشان می‌دهد.
5. `PUT .../selection` انتخاب مشتری ⇒ Resolve Policy + FinancingPlan مرتب،
   Eligibility فاز ۳ و قرارداد همکاری مؤثر؛ ساخت Decision/Offer با فریز Plan.
6. OTP سپس Confirm؛ Confirm دوباره Gate، Admission و Eligibility/Agreement روی
   Plan منجمد را چک می‌کند؛ سپس Saga تأیید.
7. Contract به‌صورت `payment_pending`؛ فعال‌سازی فقط با نتیجه معتبر FC.
   Fee/کمیسیون/تسویه از `financing_plan_code` منجمد استفاده می‌کنند.

## چرخه عمر و انتقال وضعیت

```text
open → confirming → processing → verify_pending → completed
```

وضعیت‌های پایانی: `canceled`، `expired`، `unavailable`. Generation با انتخاب
دوبارهٔ CreditKind متفاوت افزایش می‌یابد؛ Preference پذیرنده Generation را
عوض نمی‌کند. فعال‌سازی قرارداد فقط پس از نتیجهٔ معتبر FC.

## چرخه مشترک پذیرش مالی و تکمیل در سه کانال

ایجاد Checkout، اتصال مشتری، Decision، Offer و انتخاب طرح، اعتبار را رزرو یا مصرف نمی‌کنند. Claim انحصاری در مرحلهٔ پذیرش Confirm مالی روی Credit Owner در PostgreSQL گرفته می‌شود؛ تعهد خرید دوم همان شخص (حتی حساب یا محصول اعتباری دیگر) پیش از ایجاد Contract/Attempt/RPC مالی رد می‌شود. Claim در نتیجهٔ نامعلوم، Retry و Restart محفوظ است. با ثبت معتبر تعهد و فعال‌سازی قرارداد و Exposure، فقط Claim همان خرید به‌صورت اتمیک آزاد می‌شود. خرید قبلی در `verify_pending` یا `cancellation_pending` پس از ثبت Exposure مانع خرید جدید با اعتبار باقی‌مانده نیست.

Point منتشرشده بدون Outlet صوری، وضعیت واقعی Checkout و نسخهٔ Point/Link را نگه می‌دارد. تکمیل Payment Link به‌صورت `automatic` و تکمیل POS/Website با `merchant_verified` قبل از Deadline ثبت می‌شود. Merchant Sales فروش تکمیل‌شدهٔ واقعی را با حفظ دامنهٔ مجاز نمایش می‌دهد. مهلت Verify اگر بگذرد، `cancellation_pending` پایدار است؛ Position یا پرداخت تسویهٔ جدید شروع نمی‌شود، ولی بازیابی فرمان مجاز قبلی محفوظ است. تا دریافت شاهد معتبر آثار ثبت‌شده، Exposure و شواهد حفظ و از لغو مالی صوری خودداری می‌شود. [تصمیم انقضای Verify و لغو مالی](#verification-timeout-and-deferred-financial-cancellation) را ببینید.

شکست قطعی قابل‌تلاش پیش‌پرداخت تا مهلت معتبر، همان قرارداد و Checkout را `open` می‌کند. Retry معتبر جدید هویت Attempt مستقل دارد و اعتبار، منبع خرید و مهلت را مجدداً بررسی می‌کند. بازپخش همان فرمان، Attempt جدید نمی‌سازد. نتیجهٔ نامعلوم یا متناقض نیازمند بازیابی همان فرمان است. لغو امن با احراز مالکیت و شواهد قطعی انجام می‌شود؛ TTL نشست به‌تنهایی مجوز آزادسازی مالی نیست.

## Preference در برابر Selection

- `preferred_credit_kind`: فقط پیش‌فرض UI (Partner).
- `selected_credit_kind`: انتخاب مشتری ⇒ Decision/Offer.
- Preference گزینه‌ها را محدود نمی‌کند و Offer نمی‌سازد.

## حل FinancingPlan

Policy لیست مرتب کد Plan می‌دهد؛ اولین Plan فعال، مجاز برای Merchant/Channel و
سازگار با مبلغ انتخاب می‌شود و نسخهٔ دقیق روی Allocation/Contract منجمد می‌شود.
هویت Plan دیگر از تعداد قسط مشتق نمی‌شود.

## یکپارچه‌سازی‌ها

- **Merchant:** Partner API با Terminal؛ Inquiry + Verify مرجع Fulfillment.
  مسیر مستقیم `checkout-decisions` حذف شده است.
- **Frontend Hosted:** GET → `PUT .../selection` → OTP → Confirm.
  `POST .../start` حذف شده است.
- **FC:** `payment_pending` قبل از Redirect؛ فعال‌سازی فقط با Event معتبر.
  Payment Link از مسیر مشترک مالی استفاده می‌کند.

## منسوخ / حذف‌شده در فاز ۵

- `OfferPreparationMode` و ساخت Offer قبل از انتخاب مشتری.
- `POST .../start`.
- `POST /checkout-decisions` و `.../contracts`.
- Admin Toggle قدیمی CreditKind پذیرنده.
- مشتق‌سازی هویت Plan از تعداد قسط در Origination.

## تصمیم‌های بازبینی مستقل

**P5-01: پذیرش ریسک.** پس از اتصال مالک شماره با Customer Reference و پیش از OTP، نمایش محدود مانده اعتبار طبق تصمیم مالک محصول برقرار است. فروشنده هم توکن Checkout را دارد و می‌تواند همین سطح فعلی Hosted را ببیند. اتصال مشتری، مجوز خرید نیست؛ اطلاعات جدید نمایش داده نمی‌شود. Payment Link همچنان احراز عادی مشتری را می‌خواهد.

**P5-07: لغو مشروط به رسید معتبر در محدوده بدون پیش‌پرداخت FC V10.** [تصمیم فعلی انقضای Verify و لغو مالی](#verification-timeout-and-deferred-financial-cancellation) مرجع این محدودیت است. شروع لغو دستی عمومی، Refund مستقل و ارسال Recovery جدید فاز ۴ همچنان معوق هستند.

نمایش پیش‌نمایش، انتخاب و پیشنهاد قبلی از کد و نسخهٔ واقعی طرح، تعداد اقساط و الزام پرداخت اولیه استفاده می‌کند؛ انتشار نسخهٔ تازه تاریخچه را عوض نمی‌کند. رد مخصوص یک محصول در نبود منع عمومی مانع انتخاب محصول دیگر نیست. پیش‌نمایش راهنماست؛ پذیرش قطعی در مرز ایجاد تعهد و نتیجهٔ معتبر Financial Core جداگانه تعیین می‌شوند.

<a id="verification-timeout-and-deferred-financial-cancellation"></a>

## انقضای Verify و لغو مالی مشروط به رسید معتبر

**تصمیم فعلی مالک محصول:** مسئولیت Verify برای Website/Online و POS همچنان بر عهدهٔ پذیرنده است. در کاندید FC V10، مسیر لغو خودکار فقط برای خرید بدون وجه اولیه و پس از رسید معتبر فعال‌شدنی است؛ ثبت سرویس FC و تست بین‌سرویسی همچنان شرط انتشار است. Payment Link و Acceptance Point Payment Link تکمیل خودکار پس از موفقیت مالی معتبر را حفظ می‌کنند.

### رفتار فعلی و مرزهای ایمنی

- پس از موفقیت مالی معتبر، Checkout به `verify_pending` می‌رود. سیاست v1 مهلت
  **۳۰ دقیقه** را از زمان ثبت وضعیت انتظار تأیید در `verification_deadline_at`
  ذخیره می‌کند؛ تأیید فقط پیش از آن مجاز است. مالکیت پذیرنده و Outlet، شناسهٔ
  سفارش، قرارداد فعال متصل و بازپخش هم‌هویت Verify قبلاً پذیرفته‌شده همچنان
  بررسی می‌شوند. برای Verify جدید، ساعت بیزینسی تزریق‌شده پس از گرفتن قفل
  ردیف Checkout و بررسی قرارداد فعال، درست پیش از تصمیم و ثبت تکمیل خوانده
  می‌شود. همان زمان در شرط سخت‌گیرانه SQL، رسید و Outbox استفاده می‌شود. ورود
  درخواست پیش از مهلت مجوز تأیید پس از انتظار برای Connection یا Lock نیست.
  Verify جدید در خود لحظهٔ Deadline یا بعد از آن، حتی پیش از اجرای Job انقضا،
  رد می‌شود؛ بازپخش معتبر عملیات موفق قبلی همان رسید و زمان اصلی را می‌دهد.
  مسئولیت پذیرنده به معنی تأیید خودکار BNPL نیست.
- Job زمان‌بندی‌شدهٔ `checkout_verification_expiry` ردیف‌های سررسیدشدهٔ
  `verify_pending` را دسته‌ای و با `FOR UPDATE SKIP LOCKED` قفل می‌کند، به
  `cancellation_pending` می‌برد و رویداد `bnpl.checkout.cancellation_pending.v1`
  را در همان Transaction محلی در Outbox ثبت می‌کند. sweep جداگانه برای
  خرید Online/POS با تعهد معتبر و بدون وجه اولیه، همان Saga لغو قرارداد
  (`contract_cancellation_request`) را بدون انتساب به مشتری آغاز می‌کند.
  فرمان پایدار در ژورنال ثبت و Get دقیق و در صورت receipt_not_found همان Apply
  تکرار می‌شود. رویداد Timeout فقط شاهد وضعیت است، نه رسید مالی.
- `cancellation_pending` مجوز Fulfillment نیست و لغو مالی تکمیل‌شده محسوب
  نمی‌شود. گذشت زمان یا اقدام عملیاتی به‌تنهایی مجوز `completed`/`canceled`
  کردن صوری خرید نیست. شواهد معتبر قبلی قرارداد و Exposure تا تعیین تکلیف
  معتبر مالی حفظ می‌شوند. این حالت ممکن است مدت نامحدود بماند و اعتبار قابل‌مصرف
  را کاهش دهد؛ پیگیری عملیاتی تعهد حل‌نشده لازم است، نه تغییر دستی حقیقت مالی.
  خرید قبلاً فعال‌شده طبق قواعد فعلی مالک اعتبار مانع خرید جدید با اعتبار
  واقعاً باقی‌مانده نیست.
- انتخاب اقساط تسویهٔ سررسیدشده و مجوز نهایی ارسال به FC، تکمیل تجاری دقیق همان
  Checkout متصل (`completed`) را می‌خواهند: `merchant_verified` پیش از Deadline
  برای Online/POS و `automatic` برای Payment Link. فعال‌سازی Position یا ارسال
  تسویهٔ جدید برای خرید Verify نشده/معلق ممنوع است. بازیابی فرمان‌های قبلاً
  مجازشده و ثبت نتایج معتبر تاریخی جداگانه حفظ می‌شوند؛ مرجع
  `merchantsettlementinstallmentrp.commercialCheckoutMatch` و
  `merchantsettlementuc.loadSharedClaim` است.
- گیت شروع لغو دستی عمومی `contractuc.Cancel` در Runtime همچنان غیرفعال است.
  مسیر داخلی timeout با هویت سیستمی مستقل و Saga موجود فعال است. آداپتر gRPC
  از قرارداد رسمی استفاده می‌کند و Noop فقط خطا می‌دهد. هیچ ACK یا Timeout
  به معنی رسید مالی معتبر نیست.

نقاط پیاده‌سازی: [`ExpirePendingMerchantVerifications`](../../pkg/core/usecase/checkoutsessionuc/expire_pending_merchant_verifications.go)،
[`VerifyByMerchant`](../../pkg/core/usecase/checkoutsessionuc/verify_by_merchant.go)،
[`checkoutverification/v1`](../../pkg/core/policy/staticpolicy/checkoutverification/v1/policy.go)،
[`Cancel`](../../pkg/core/usecase/contractuc/cancel.go)،
[`Saga لغو`](../../pkg/core/usecase/contractuc/cancellation_saga.go) و
[`Noop لغو`](../../pkg/adapter/external/services/financialcore/contractcancellation/noop/client.go).
پیگیری عملیاتی: [BNPL-OPS-004](../coordination/bnpl-operations/README.md#bnpl-ops-004).

پردازشگر لغو Verify، ردیف‌های آماده را با Lease پایدار و نسل کنترل‌شده
در تراکنش جداگانه دریافت می‌کند؛ دسته‌بندی خطای عملیاتی، Backoff محدود و
بازبینی آهستهٔ خطای Integrity مانع اشغال مداوم ابتدای صف می‌شود. خطای
دیتابیس یا FC اثبات نبود اثر مالی نیست. فقط رسید قطعی لغو، آثار مالی
داخلی و آزادسازی Exposure را مجاز می‌کند.

پذیرش Retry در SEP، درخواست جدید همراه رضایت صریح مشتری به FC و محدود
به `Contract.ExpiresAt` اصلی است؛ انقضای نشست بانکی قبلی به‌تنهایی حق
پرداخت یا تمدید قرارداد ایجاد نمی‌کند. شروع و نمایش لینک پرداخت عادی
همچنان تابع مهلت مؤثر (زودترین مهلت قرارداد و نشست FC) است. خود لحظهٔ
انقضا خارج از مهلت است. بازیابی فرمان ارسال‌شده و شاهد موفقیت دیررس
مسیر مستقل خود را حفظ می‌کنند؛ ۳۰ دقیقه به‌تنهایی مجوز Replacement نیست.

### مرز قرارداد و انتشار Financial Core

نسخهٔ کاندید FC V10 پکیج `parstis.financial.financingcancellation.v1`،
سرویس `FinancingCancellationService` و RPCهای `ApplyFinancingCancellation`
و `GetFinancingCancellationStatus` را منتشر کرده است. BNPL فقط Source پایدار
و Merchant Entitlement اصلی را ارسال می‌کند. رسید باید اصل بدهی، ارز و وجه
اولیه را دقیقاً اثبات کند؛ سپس لغو اقساط، کاهش اصل بدهی و Exposure یک‌بار
در تراکنش محلی انجام می‌شود. FC فقط محدوده zero-upfront را با فعال‌سازی صریح
ثبت می‌کند. نتیجه مبهم یا وجه اولیه فاقد مجوز، معلق می‌ماند.
مرجع هماهنگی: [FC-008](../coordination/financial-core/README.md#fc-008).

FC مسئول لغو کامل آثار مالی، برگشت Merchant Entitlement، اصلاح Receivable،
Payable و Fee، بازگرداندن مبلغ واقعاً وصول‌شده به کیف پول مشتری (در صورت وجود)،
بازیابی پایدار نتیجه با شناسهٔ ثابت و ارائهٔ Receipt معتبر آثار مالی Commit‌شده
است. در خرید بدون پیش‌پرداخت نباید وجه اولیهٔ غیرواقعی مسترد شود؛ در خرید با
پیش‌پرداخت، مقدار وصول‌شدهٔ واقعی و اثر کیف پول باید با شاهد FC مشخص شود.
هرگونه مبلغ وصول‌شدهٔ دیگر یا تسویه/Recovery قبلی نیز طبق قرارداد مرجع تعیین
تکلیف می‌شود. مدیریت کیف پول، موجودی و بازپرداخت با FC است و BNPL نباید کیف
پول یا منطق مستقل واریز وجه بسازد.

برای تکمیل TODO در آینده، قرارداد Wire و اعتبار Receipt (شامل تسویه ارسال‌شده
یا پرداخت‌شده و آثار Recovery)، هویت Idempotency ثابت و بازیابی Apply/Get
بعد از Timeout/ابهام/Restart، حفظ گیت‌های مالی و تجاری فعلی و نهایی‌سازی محلی
فقط پس از شاهد معتبر آثار Commit‌شده لازم‌اند. رفتار با و بدون پیش‌پرداخت،
شواهد دیررس/تکراری/متعارض، رقابت لغو و Payout و بازپخش بدون اثر مالی تکراری
در آزمون ایزوله و سپس Integration کنترل‌شده با FC بررسی شوند. در نتیجهٔ
نامعین، ردشده یا ناقص، حالت معلق و پیگیری عملیاتی حفظ شود. برای حل صوری Timeout
نباید چرخهٔ وضعیت، سیاست آزادسازی اعتبار یا قرارداد Refund فعلی تغییر کند.

## اجرای پایدار فرمان مالی Point

- شناسه فرمان، Operation، Fingerprint و ورودی تغییرناپذیر پیش از ارسال ثبت
  می‌شوند. Claim و ثبت Dispatch در تراکنش کوتاه و RPC بیرون تراکنش انجام می‌شود.
- وجود Lease معتبر به معنی «در حال پردازش» است؛ درخواست تکراری منتظر نمی‌ماند
  و RPC تازه نمی‌فرستد. فرانت در صورت خطای معنایی in-progress، همان تأیید
  قبلی را بازیابی می‌کند؛ خرید یا PaymentAttempt تازه نمی‌سازد.
- مسیر معمول Replay موفق و Lease فعال یک خواندن قفل‌شده دارد. ارسال نخست
  چهار دستور SQL و بازیابی پس از انقضای Lease سه دستور دارد؛ تطبیق نتیجه
  دو دستور دارد. این تعداد بدون احتساب کنترل تراکنش، رقابت استثنایی INSERT
  و Queryهای دامنه است و به مدت Lease وابسته نیست.
- Exact Replay فقط با همان هویت و ورودی انجام می‌شود. در عملیات تسویه بدون
  تضمین Replay، نتیجه مبهم پایدار می‌ماند و خودکار ارسال مجدد نمی‌شود.
- Generation و LeaseToken مالک اجرا را مشخص می‌کنند. شواهد معتبر دیررس با
  هویت کامل فرمان و تاریخچه Dispatch تطبیق داده می‌شوند. موفقیت کامل و
  سازگار می‌تواند فرمان را نهایی کند؛ پاسخ ناقص یا متعارض Worker قدیمی
  Lease جدید را پاک نمی‌کند. شناسه معتبر و غیرصفر UUID تعهد FC، حتی در
  پاسخ ناقص، نگهداری می‌شود؛ شناسه نامعتبر یا غایب هیچ شاهد قابل اعتمادی
  ایجاد نمی‌کند. پیش از Parse، ساختار کامل شناسه اعتبارسنجی می‌شود؛ فرم
  canonical، هگز ۳۲ رقمی، آکولاد صحیح و پیشوند `urn:uuid:` با حروف بزرگ
  و کوچک معتبرند. UUID صفر، فضای خالی حتی ابتدا و انتها، پیشوند و پسوند
  نامعتبر، آکولاد یا wrapper دلخواه، جداکننده و نویسه نامعتبر رد می‌شوند.
  Scan متنی دیتابیس و decoding متن/JSON از همان اعتبارسنجی استفاده می‌کنند؛
  UUID باینری ۱۶ بایتی دیتابیس همچنان پذیرفته می‌شود مگر صفر باشد.
  ستون مستقل تعهد قرارداد از نوع UUID در PostgreSQL است؛ مرجع عمومی
  Receivable جداست.
  شواهد ناقص موفقیت محسوب نمی‌شوند. Replay Metadata وارد نتیجه مالی نمی‌شود؛
  زمان با دقت میکروثانیه دیتابیس مقایسه می‌شود و دقت اعداد JSON حفظ می‌شود.
- مغایرت مالی حل‌نشده مستقل از وضعیت اجرای فرمان است. `conflict_evidence`
  شاهد معتبر متعارض، Generation، زمان کشف و علت را به‌صورت افزایشی کنار
  شواهد اولیه و هویت تغییرناپذیر فرمان ثبت می‌کند. موفقیت قبلی حفظ می‌شود؛
  پاسخ سازگار بعدی تعارض را رفع نمی‌کند. Claim، Replay و عملیات وابسته
  جدید از شاهد متعارض استفاده نمی‌کنند. ثبت تعهد قرارداد شاهد را تحت قفل
  بررسی می‌کند. فرمان فعال‌سازی Position به تعهد موفق فروش مبنای ایجاد
  وابسته است؛ شناسه فرمان تعهد از ContractID مشتق می‌شود و نوع، شناسه و
  نسخه منبع، مرجع خارجی Merchant و شناسه معتبر تعهد تطبیق داده می‌شوند.
  درخواست تسویه جداگانه به تعهد همان فروش و اجرای پذیرفته‌شده Position
  (هویت و نتیجه دقیق فعال‌سازی)، مقصد پین‌شده و ارز متکی است. تعارض تعهد
  یک فروش فقط همان فروش را متوقف می‌کند؛ تعارض Position تمام عملیات جدید
  متکی به همان Position را متوقف می‌کند. تعهد فروش مبنای فعال‌سازی، پیش‌نیاز
  تسویه فروش مستقل دیگری که Position را به اشتراک می‌گذارد نیست.
- تمام رکوردهای اجرای پیش‌نیاز و فرمان مقصد در تراکنش Claim با ترتیب صعودی
  UUID و هرکدام یک بار قفل می‌شوند. وابستگی تکراری یا به خود رد می‌شود.
  Claim و ثبت Dispatch تنها با موفقیت، تعلق و نبود مغایرت پایدار در تمام
  پیش‌نیازها commit می‌شوند. Receipt ذخیره‌شده نیز با نتیجه اجرا و همین
  پیش‌نیازها تطبیق می‌یابد؛ خواندن سابقه به معنی مجوز عملیات جدید نیست.
  اگر تعارض قبل از Claim commit شود RPC تازه ارسال نمی‌شود. اگر بعد از
  Claim ثبت شود، تراکنش دیتابیس نمی‌تواند RPC خارجی آغازشده را اتمیک لغو
  کند؛ نتیجه معتبر دیرهنگام همان عملیات حفظ و تطبیق می‌یابد، بدون رفع
  خودکار تعارض یا صدور مجوز ارسال مجدد. RPC زیر قفل انجام نمی‌شود.
  شمار SQL عادی تغییر نکرده است؛ فعال‌سازی Position یک و Claim تسویه
  دو خواندن قفل‌شده اضافه دارند. تراکنش جداگانه بررسی Position پیش از Claim حذف شد.
- در PostgreSQL تاریخچه `conflict_evidence` آرایه مرتب JSONB است؛ تمام
  عناصر قبلی با ترتیب، تکرار و محتوای دقیق JSONB باید prefix تاریخچه جدید
  بمانند. containment به‌تنهایی کافی نبود. در Map شواهد نیز مقادیر قبلی
  با برابری JSONB حفاظت می‌شوند و فقط افزودن fact جدید مجاز است. Map
  DispatchToken دارای UUID اسکالر است و کنترل containment موجود برای
  کلیدهای قبلی کافی است. حفاظت نتیجه موفق، Generation و Lease حفظ شده.
  Kafka فقط خطای معنایی مغایرت پایدار را به مسیر موجود DLQ می‌فرستد؛
  تعارض عادی و InProgress همچنان قابل Retry هستند. API رسمی رفع مغایرت
  در این مرحله وجود ندارد؛ شاهد را برای بررسی عملیاتی با مرجع FC حفظ کنید.
- تاریخچه DispatchToken از نوع JSONB و افزایشی باقی مانده است. آزمایش
  PostgreSQL 18.4 با ۱، ۱۰، ۱۰۰ و ۱۰۰۰ Dispatch به‌ترتیب حدود ۵۰، ۴۵۹،
  ۴۵۹۶ و ۴۶۸۹۷ بایت اندازهٔ JSONB نشان داد. مجموع زمان سرور برای چهار
  مرحله در ۱۰۰۰ Dispatch حدود ۳٫۵ میلی‌ثانیه بود (بدون هزینه شبکه، تراکنش
  و Go). TOAST مقادیر بزرگ را مدیریت می‌کند؛ فعلاً شواهدی برای بازطراحی،
  پاک‌کردن تاریخچه یا تعیین سقف مصنوعی وجود ندارد. آزمایش مستقل PostgreSQL
  18.7 با نقش محدود runtime، برای تاریخچه تعارض ۰، ۱، ۱۰، ۱۰۰ و ۱۰۰۰
  مشاهده، به‌ترتیب ۰٫۰۹۰، ۰٫۱۵۷، ۰٫۲۴۱، ۱٫۴۹۳ و ۱۰٫۹۱۲ میلی‌ثانیه
  به‌ازای هر رکورد (Claim عادی در صفر، افزودن یک مشاهده در بقیه) نشان داد.
  در ۱۰۰۰ مشاهده، کنترل containment قبلی ۲۳۶٫۷۱۹ ms طول می‌کشید.
  این اندازه‌گیری مصنوعی فقط زمان سرور و بدون هزینه شبکه، Go و commit است.
  هیچ جدول یا رفت‌وبرگشت SQL جدید در Application یا پاک‌سازی History اضافه نشده.
- در بازبینی تاریخی یک خرید Point پس از شکست قطعی پیش‌پرداخت و نبود شواهد وصول یا Entitlement فوراً لغو می‌شد. در پیاده‌سازی بعدی Retry (کامیت `fb235373`)، تا زمانی که شروع پرداخت در مهلت مؤثر مجاز است، همان Checkout دوباره `open` می‌شود؛ بعد از آن مهلت یا در لغو صریح مجاز، تنها خرید بدون شاهد مالی به‌صورت اتمیک خاتمه می‌یابد. Retry مجاز کلید تازه و Predecessor شکست‌خورده دارد و Replay تلاش موجود را برای فرمان جدید استفاده نمی‌کند. مرجع اجرایی [point_terminal_payment.go](../../pkg/core/usecase/checkoutsessionuc/point_terminal_payment.go)، تابع `applyPointUpfrontFailure` است. [قرارداد فعلی Retry](#checkout-payment-retry) را ببینید. نتیجهٔ نامعلوم
  معلق می‌ماند. موفقیت معتبر دیرهنگام برای تلاش خاتمه‌یافته ثبت و وارد
  Reconciliation می‌شود، نه اینکه نادیده گرفته شود یا خریدی تازه بسازد.
  شکست معتبر پس از موفقیت ثبت‌شده، یا موفقیت دیگری با زمان وصول معتبر
  متفاوت، به‌صورت پایدار وارد Reconciliation می‌شود؛ تلاش موفق و Exposure
  قبلی بازنویسی یا Reverse نمی‌شوند. مشاهده ناموفق، تأیید کاربرد پرداخت
  موفق به FC نمی‌فرستد. Recovery از نبود یا انقضای Lease شکست مالی استنتاج
  نمی‌کند و موفقیت تکراری حین اجرای Entitlement ارسال دوم ایجاد نمی‌کند.
- این تغییراتِ بازبینی تاریخی به‌خودی‌خود مسیر مستقل تأیید مالی Point یا ارسال خودکار تسویه را فعال نمی‌کردند؛ این جمله گزارش وضعیت فعلی قابلیت نیست. برای آن به بخش‌های فعلی پذیرش، تکمیل و تسویه رجوع کنید.

<a id="checkout-payment-retry"></a>

## قرارداد Retry پرداخت Checkout

این قرارداد برای POS، Website، Hosted Checkout، Outlet Payment Link، Point
Payment Link و ادامهٔ خرید با احراز هویت مشترک است. Endpoint عمومی Confirm
برای اولین پرداخت و همهٔ Retryهای صریح خریدار همان Endpoint قبلی است.
انتخاب هویت مالی و تلاش قبلی متعلق به Backend است. پرداخت اولیهٔ قطعاً ناموفق
تا مهلت مؤثر پرداخت می‌تواند با همان Contract و Decision به `open` برگردد؛
بعد از لغو امن و مجاز، خرید دیگری با رعایت پذیرش عادی ممکن است.

### ورودی عمومی و احراز اختیار

- فرانت برای نخستین Confirm و هر تلاش صریح تازهٔ خریدار یک `Idempotency-Key`
  مستقل می‌سازد. طول Key پس از Trim از ۱ تا ۲۵۶ بایت است؛ هدر غایب، خالی،
  تکراری یا مبهمِ دارای جداکنندهٔ کاما رد می‌شود. از Backend نباید Key،
  Token یا نسخهٔ عمومی مخصوص Retry صادر شود؛ `retry_payment_token` حذف شده
  و ارسال `PaymentAttemptID` داخلی به عهدهٔ فرانت نیست.
- برای بازپخش ناشی از شبکه همان Key و همان Payload بیزینسی ارسال می‌شود.
  OTP شاهد موقت احراز اختیار است، نه هویت مالی. تمام کنترل‌های OTP، هویت،
  Permission، مالکیت و Generation پابرجا هستند؛ فقط کانال‌های OTPدار همان
  کد موجود را می‌فرستند. Payment Link احراز هویت‌شده با همان Key و
  Generation و بدون OTP خرید عمل می‌کند.
- GET/status می‌تواند `payment_retry_available` یا `next_action=retry_payment`
  را گزارش دهد؛ این مشاهده تضمین پذیرش نیست و Backend خرید را مجدداً
  اعتبارسنجی می‌کند. پس از گم‌شدن پاسخ یا مصرف OTP از Status/Polling موجود
  استفاده شود. OTP مصرف‌شده مجوز اقدام عمومی تازه نیست. نتیجهٔ نامعلوم
  نیازمند Recovery و Reconciliation است، نه Key جدید. `payment_required`
  نمایش اقدام فعلی است و از حالت Activation تثبیت‌شده جدا است.

```http
POST /api/v1/checkout-sessions/{checkout_session_token}/confirm
Idempotency-Key: 550e8400-e29b-41d4-a716-446655440001
Content-Type: application/json

{"expected_evaluation_generation":1,"otp_code":"123456"}
```

### هویت فرمان، predecessor و هم‌زمانی

- فرمان شناخته‌شده با `checkoutPaymentIdempotencyKey` و شاخص یکتای مربوط
  به Installment به همان PaymentAttempt پایدار اولیه برمی‌گردد؛ شکست
  آن مجوز انتخاب آخرین رکورد نیست. Confirm اولیه به Saga/Point Claim
  اولیهٔ خود وابسته است و Replacement نیست. فرمان دیده‌نشده فقط می‌تواند
  تلاش قطعاً شکست‌خوردهٔ واجد شرایطِ فعلی را هدف بگیرد. Attempt جدید با
  `retry_of_attempt_id` تغییرناپذیر ایجاد می‌شود؛ قرارداد/Exposure دیگری
  ایجاد نمی‌شود.
- حداکثر یک Attempt اولیهٔ فعال یا حل‌نشده، یک Replacement به‌ازای هر
  Predecessor و یک تلاش موفق به‌ازای هر Installment مجاز است. بعد از موفقیت،
  شاهد پرداخت/اعمال، نتیجه نامعلوم، شکست/لغو حل‌نشده، Reconciliation یا
  Manual Review تلاش جدید مجاز نیست. شکست/لغو قبلی باید قطعی باشد.
- Snapshot و Key مالی و Receipt فرمان برای Recovery زیرساختی ثابت می‌مانند.
  Retry صریح خریدار با Retry زیرساختی فرق دارد؛ نباید بودجهٔ Retry زیرساخت
  را صفر کند. سقف شمارشی فرضی برای Retry صریح خریدار اضافه نشود.
- Fencing داخلی بدون فیلد عمومی حفظ می‌شود: Retry عمومی Attempt مشاهده‌شده
  را نگه می‌دارد و زیر قفل Contract/Attempt، `current.ID` را دوباره بررسی
  می‌کند. Point در نخستین خواندن Backend (از جمله GET داخلی طبقه‌بندی
  Confirm HTTP) شناسهٔ Attempt را ثبت می‌کند و آن را در خواندن‌های مالکیت
  و Offer حمل می‌کند؛ اول فرمان شناخته‌شده را حل کرده و پس از پذیرش بیرونی
  زیر قفل تراکنش شناسه را مقایسه می‌کند. OTP continuation شناسهٔ مشاهده‌شده
  زیر قفل OTP را داخلی حمل می‌کند. Confirm اولیه که منتظر Saga/Claim است
  بدون پذیرش تازه به Replacement تبدیل نمی‌شود.
- Retry تازه باید مهلت و وضعیت Contract، Session، Customer/Credit Owner،
  اعتبار/ضمانت، Merchant/Source، توافق حقوقی جاری و شواهد Point، کانال و
  تسویهٔ مربوط را بازبینی کند. مبلغ، ارز، اقساط، مقصد پین‌شده و Policy
  تغییر نمی‌کنند. ترتیب Lock و مرز تراکنش حفظ می‌شود و فراخوانی خارجی در
  تراکنش نیست. اگر وضعیت محلی قابل مشاهدهٔ اعتبار (از جمله حساب لغوشده،
  منقضی یا اعتبار ناکافی) فرمان جدید را رد کند، OTP درست نباید مصرف شود.
  پس از بررسی کد و طبقه‌بندی فرمان شناخته‌شده، حساب و Allocation تثبیت‌شده
  بدون Lock ردیف تازه در تراکنش OTP خوانده می‌شوند؛ تراکنش مالی بعدی
  مجدداً کنترل مقتدرانه زیر Lock را انجام می‌دهد و تغییر بعد از مصرف OTP
  نیز در آن مرز رد می‌شود.
- خرید بدون پیش‌پرداخت نباید Attempt اولیهٔ مصنوعی یا Entitlement تکراری
  بسازد. با وجود فرض بیزینسی مالک که FC پس از شکست/لغو قطعی موفقیت مالی
  اعلام نمی‌کند، شواهد دیررس/متناقض و Reconciliation تدافعی حفظ می‌شوند.
  Fake FC اثبات این فرض برای سرویس واقعی نیست.

#### سه سناریوی متمایز K1/K2

1. بعد از شکست A، کلید K1 برای B ثبت شد. بازپخش K1 بعد از شکست B فقط به B
   برمی‌گردد و حتی با OTP تازه C نمی‌سازد.
2. K2 دیده‌نشده برای اولین بار بعد از شکست قطعی B وارد شد؛ اگر تمام شرایط
   پذیرش فعلی برقرار باشند می‌تواند C با Predecessor ثبت‌شدهٔ B بسازد.
   فرانت نیازی به ارائهٔ شناسهٔ B ندارد.
3. K1 و K2 هم‌پوشان هر دو A شکست‌خورده را می‌بینند. K1 تلاش B را Commit
   می‌کند. حتی اگر B پیش از ادامهٔ K2 شکست بخورد، K2 حق تغییر هدف به C
   ندارد. فرمان شناخته‌شده قبل از تعارض Predecessor بررسی می‌شود و Replay
   هم‌زمان K1 همچنان به B می‌رسد.

### شکست تراکنش و بازیابی

Rollback قطعی محلی با Commit نامعین متفاوت است. تراکنش ردشده نباید Attempt،
Snapshot آیتم، Key/Lineage، تغییر Contract، Claim آزادشده یا Outbox ناقص
باقی بگذارد. همان Key بعد از Rollback قابل تکرار است. Attempt که Commit
شده ولی ACK آن گم شده با همان Key، حتی از Pool یا UseCase تازه، قابل بازیابی
می‌ماند؛ Predecessor، هویت مالی، Fingerprint یا Payload جدید ساخته نمی‌شود.

ارسال FC و Commit PostgreSQL یک تراکنش توزیع‌شده نیستند. اگر FC یک
PaymentSession بسازد ولی BNPL نتواند پاسخ را ثبت کند، Reservation/Lease و
Recovery موجود فقط همان هویت و Payload را می‌فرستند؛ Attempt/اثر مالی جدید
مجاز نیست. پس از گم‌شدن ACK ثبت موفق نتیجه، Replay از Attempt و Metadata
پرداخت Contract ثبت‌شده استفاده می‌کند و Create دیگری به FC نمی‌فرستد.
تعداد RPC با تعداد PaymentSessionهای یکتای ثبت‌شده فرق دارد؛ ارسال دوبارهٔ
RPC همسان و Idempotent پرداخت دوم نیست. خطای انتقال شاهد تغییر/Restore
موفقیت ثبت‌شده نیست.

#### شواهد آزمون تراکنش

- `TestE2E_CheckoutReplacementTransactionFaults` در
  [checkout_commit_fault_test.go](../../test/e2e/checkout_commit_fault_test.go)
  سه مسیر UseCase عمومی، HTTP احراز هویت‌شدهٔ Outlet و HTTP Point منتشرشده
  را با Predecessor شکست‌خورده آزمایش می‌کند: رد SQL پیش از COMMIT، رد
  COMMIT با Constraint معوق، Commit Attempt با ACK گم‌شده، رد Commit نتیجه
  پس از موفقیت Fake FC، و Commit نتیجه با ACK گم‌شده. Trigger ایزولهٔ
  PostgreSQL روی INSERT آیتم شکست ایجاد می‌کند؛ Constraint Trigger معوق
  COMMIT واقعی را رد می‌کند. QueryTracer آزمایشی pgx قبل از تبدیل خطای
  Adapter تفاوت INSERT و COMMIT را نشان می‌دهد. Connection مستقل وضعیت
  پایدار را Assert می‌کند. Pool decorator آزمایشی اجازهٔ Commit واقعی و
  مشاهدهٔ مستقل آن را می‌دهد، سپس خطای مصنوعی تحویل Application می‌دهد؛
  قطع واقعی شبکه شبیه‌سازی نشده و Hook تولیدی اضافه نشده است.
- هر کانال با یک Attempt ناموفق شروع و پس از پنج فرمان Replacement به
  شش Attempt و شش PaymentSession یکتای Fake FC می‌رسد. مجموع
  CreateCheckoutPayment RPCها هفت است، شامل یک Replay همسان بعد از
  Rollback نتیجهٔ FC؛ RPC اولیهٔ لینک جداگانه شمرده می‌شود. Rollback
  محلی یا مرز Lost-ACK محلی پیش از Commit پرداخت تازه نمی‌فرستند. Replay
  همان فرمان Attempt دیگری ایجاد نمی‌کند. تعداد Contract، Claim موجود
  و Exposure ثابت‌اند؛ Entitlement جدید ساخته نمی‌شود و تراکنش ردشده Outbox
  تازه ثبت نمی‌کند. بازیابی عمومی با Pool فیزیکی تازه PostgreSQL و آزمون
  لینک با UseCase و HTTP routing دوباره ساخته‌شده و فقط Receiptهای Fake FC
  قبلی انجام می‌شود؛ نه FC واقعی یا Restart سرویس تولیدی.
- `TestE2E_InitialCheckoutAttemptPreCommitRollback` با خطای موقت SQLSTATE
  40001 در نخستین INSERT آیتم Attempt ثابت می‌کند که Contract، Attempt
  و پرداخت FC بعد از شکست وجود ندارند، ولی Saga و Claim اصلی باقی می‌مانند.
  Worker و Pool تازه همان Saga و Key را به دقیقاً یک Contract، Attempt
  و PaymentSession FC بازیابی می‌کنند.

### رقابت مصرف OTP و نتیجهٔ معتبر پرداخت

در Hosted Checkout لینک‌شده پرداخت Submit‌شدهٔ فعال می‌تواند همراه OTP
تازه باشد؛ فرمان شناخته‌شده همان پرداخت را بازیابی می‌کند ولی فرمان جدید
Replacement مجاز نمی‌کند. موفقیت قطعی ثبت‌شده قبل از Authorization مصرف
OTP باید فرمان را بدون مصرف Challenge صحیح رد کند. شاهد مالی Unknown یا
Pending نیز پرداخت تازه را مجاز نمی‌کند. شکست قطعی تکراری نتیجهٔ مالی
جدیدی نیست و Retry واجد شرایط را رد نمی‌کند؛ موفقیت بعد از شکست قطعی
شاهد متناقض است، نه انتقال عادی Retry.

تراکنش OTP لینک‌شده به ترتیب Saga، Contract، PaymentAttempt، CheckoutSession
و OTPChallenge را Lock می‌کند. پردازش نتیجه با Collections coordination
ترتیب CustomerProfile، Contract، Installments، PaymentAttempt و
CheckoutSession دارد. ادامهٔ لینک‌شده نباید بعد از Lockهای Application
روی CustomerProfile قفل ردیف بگیرد. Association قفل‌شدهٔ Session، هویت
تغییرناپذیر Profile با `customer_profiles_identity_immutable` و FK موجود
خواندن عادی Profile را در همان تراکنش ممکن می‌کنند. هر دو شناسهٔ Customer
با CRS preflight مقایسه می‌شوند و هیچ کنترل هویت، Phone، Generation،
Eligibility، مالی یا مالکیت حذف نمی‌شود. خرید اولیهٔ بدون Link قفل
Customer قبلی را حفظ می‌کند. `beginConfirm` لینک‌شده نیز Profile ثابت
را بدون قفل معکوس می‌خواند؛ ادامه/Replay است، نه پذیرش تازه. پذیرش مالی
نهایی Lockهای مقتدرانهٔ خود را حفظ می‌کند.

مصرف OTP و Confirm دو تراکنش محلی مجزا هستند. اگر OTP Commit شود و نتیجه
پیش از ادامهٔ Confirm برسد، مسیر بازیابی Status Polling است؛ Restore کد
مصرف‌شده یا پرداخت اضافی برای جبران Lost Response مجاز نیست. تلاش تازهٔ
واجد شرایط OTP تازه و Key دیده‌نشده دارد، ولی Replay Key شناخته‌شده همان
هویت مالی را حفظ می‌کند. پرداخت ثبت‌شده صرفاً برای بازیابی پاسخ جایگزین
نمی‌شود. کد نادرست بودجهٔ تلاش احراز را مصرف می‌کند؛ کد درست که به علت
مانع محلی مشهود رد شود آن را مصرف نمی‌کند. RPC مالی خارجی در تراکنش OTP
انجام نمی‌شود. این رفتار به معنی Atomicity توزیع‌شده بین BNPL و FC نیست.

`TestE2E_HostedOTPPaymentResultRace` در
[otp_payment_result_race_test.go](../../test/e2e/otp_payment_result_race_test.go)
قفل PostgreSQL واقعی، HTTP Hosted، Fake FC و ترتیب تولیدی Collections
coordination را آزمایش می‌کند. قبل از اصلاح، Gate قطعی دو Deadlock با
SQLSTATE 40P01 حوالی MarkVerified و پس از Commit تراکنش OTP بازتولید کرد.
نتیجه‌اول، OTP‌اول، شروع هم‌زمان، فرمان Unknown، After-Commit، شکست
تکراری و Reconciliation با Assert مستقل ردیف و Barrier محدود (نه Sleep)
پوشش داده شدند. Website از Fixture عادی و POS از مسیر Hosted مشترک با
اسکن آزمایشی SQL/Typed برابر برای GPS استفاده کرد؛ اسکن Scalar قبلی Repo
پیش از Selection Panic می‌دهد. این Workaround اصلاح GPS تولیدی یا اثبات
عبور کل Create POS بدون تغییر نیست.

### مرجع پیاده‌سازی و آزمون

مسیرهای اصلی: `contractuc/checkout_payment_attempt.go`،
`contractuc/retry_point_checkout_confirmation.go`، `checkoutsessionuc/confirm_external.go`،
`checkoutsessionuc/confirm.go`، `checkoutsessionuc/confirm_published_point_checkout.go`،
و `checkoutsessionrp/point_buyer_session.go`. قیود و Triggerهای موجود
`000_schema.sql` حفظ می‌شوند. فقط PostgreSQL ایزوله و Fake FC برای تست،
نه دیتابیس کاری یا عملیات مالی واقعی. قواعد فنی قابل استفادهٔ عمومی در
[راهنمای توسعه](../ai/development-rules.md) و
[معماری REST](../ai/rest-resource-architecture.md) هستند؛
[نسخهٔ انگلیسی](checkout-architecture.md#checkout-payment-retry) مرجع
متناظر همین قرارداد است.
