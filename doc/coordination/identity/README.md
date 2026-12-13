# هماهنگی BNPL با Identity و Customer Reference

Identity مرجع Subject، سازمان و ویژگی‌های حقوقی معتبر خودش است. Customer Reference (CRS) مرجع `external_customer_id` است. BNPL صاحب CustomerProfile، CreditOwner، BusinessPartner داخلی، اعتبار و چرخهٔ Signing Authority است. این شناسه‌ها معادل یکدیگر نیستند.

<a id="identity-001"></a>

## IDENTITY-001: Subject، Person و اعتبار مشترک

**فاز ۵، P5-01:** اتصال مشتری از راه مالکیت شمارهٔ موبایل در Customer Reference با مجوز خرید OTP یکی نیست؛ مرز Subject خارجی و شناسهٔ داخلی مشتری تغییر نکرده است. کنترل مالکیت باید دوباره انجام شود. برای Online/POS ورود جدید اضافه نمی‌شود؛ Payment Link همچنان ورود عادی مشتری می‌خواهد. پذیرش مشترک: هویت صحیح در برابر تغییر مالکیت شماره و عدم افشای اطلاعات افزوده.
**فاز:** ۱/۲ · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای اثرگذاری هویت واقعی و اعتبار مشترک بله.

JWT و Gateway شناسهٔ `x-auth-subject-id` را می‌دهد؛ مسیر اعتبار با موبایل canonical از CRS و وضعیت `ACTIVE` به `external_customer_id` می‌رسد. مالک شخصی باید به یک شناسهٔ پایدار شخص و شواهد مجاز مرتبط باشد؛ شناسهٔ پروفایل، شمارهٔ تلفن یا اپراتور جای Owner نیست. از Identity/CRS توافق دربارهٔ ثبات Person identity، پیوند Subject/Customer، تغییر موبایل، چند پروفایل، و رسید قابل بازپخش درخواست می‌شود. در حال حاضر [Proto CRS](../../../proto/customer/reference/v1/customer.proto) سطح `ResolveCustomerByMobile` و `GetCustomer` را نشان می‌دهد؛ وجود فیلد/Feed تازه برای Person از همین Proto نتیجه نمی‌شود. نمونهٔ مفهومی `authenticated_subject_id → CRS customer_id → stable person evidence`. پاسخ ناقص/غیرفعال اعتبار جدید نسازد و تغییر بعدی هویت نباید بدهی تاریخی را جابه‌جا کند. تکرار همان درخواست تحت همان شواهد باید بدون مالک دوگانه عمل کند. پذیرش: دو پروفایل یک شخص، تغییر شماره، مغایرت Subject و CRS، و سرویس خارج از دسترس. منابع: [معماری اعتبار](../../architecture/credit-architecture.md)، [گزارش فاز ۲](../../delivery/phase-2-independent-review.md).

**فاز ۶، مسئول Identity/CRS/Gateway:** ساخت Payment Link Checkout به JWT مشتری، موبایل canonical از Gateway و `ResolveCustomerByMobile` در CRS متکی است. Subject خارجی و CustomerProfile داخلی یکی نیستند؛ هیچ شناسهٔ داخلی مشتری از درخواست پذیرفته نمی‌شود. ادامهٔ احرازشده Subject را به صاحب همان Session نگاشت می‌کند، مستقل از ابطال/انقضای لینک. Payment Link OTP خرید ندارد؛ Online/POS به phone + OTP موجود ادامه می‌دهد. پذیرش مشترک پیش از عرضه: مالک پس از ورود دوباره همان Session را می‌خواند، مشتری دیگر نمی‌تواند ادامه دهد و تغییر شماره یا binding نامعتبر خرید را به پروفایل دیگری نمی‌برد. [مسیرها](../gateway/README.md#gateway-004) و [مرز هویت](../../../AGENTS.md). نسخه و grant محیط هدف هنوز تأیید نشده‌اند.

<a id="identity-002"></a>

## IDENTITY-002: Organization و BusinessPartner
**فاز:** ۲/۳ · **اولویت:** بالا · **وضعیت:** `external_implementation_pending` · **مانع Production:** برای ثبت و بهره‌برداری سازمانی بله.

[Proto پیشنهادی](../../../proto/identity/organization/v1/organization.proto) `OrganizationService.GetOrganization`: درخواست `{"organization_id":"<identity-org-id>"}`، پاسخ `{"organization_id":"<same-id>","display_name":"<verified-name>","status":"ORGANIZATION_STATUS_ACTIVE","aggregate_version":12}`. دسترسی سرویس‌به‌سرویس mTLS؛ شناسهٔ خارجی باید دقیقاً با درخواست منطبق باشد. برای non-ACTIVE/نامعتبر/timeout، ایجاد BusinessPartner جدید انجام نشود. تکرار همان Organization به همان BusinessPartner داخلی برگردد؛ عملیات و بازپرداخت تاریخی به وضعیت تازه سازمان وابسته نشود. تیم Identity RPC نسخه‌دار، وضعیت‌ها و معنای version را با طرف قرارداد تأیید کند. پذیرش: چهار وضعیت، malformed، هم‌زمانی lifecycle با bind و تکرار ثبت. مرجع: [Organization contract](../../integration/identity/organization-contract.md) و [BusinessPartner](../../architecture/business-partner-integration.md).

<a id="identity-003"></a>

## IDENTITY-003: رویهٔ اثبات اختیار امضا و Authorization Context
**فاز:** ۳، وابستگی عملیات فاز ۴ · **اولویت:** بالا · **وضعیت:** `awaiting_confirmation` · **مانع Production:** برای صدور یا پذیرش حقوقی معتبر بله.

از Identity/Merchant دربارهٔ شواهد قانونی قابل تصدیق، نقش نماینده، سازمان/فروشنده هدف، دامنه مبلغ/ارز، بازه اعتبار و شناسه یا نسخهٔ تاریخی مدرک توافق لازم است. نمونهٔ مفهومی `subject + external_party_id + verified_authority_evidence + authority_scope + validity`. قالب مدرک یا RPC جدید تأیید نشده است؛ [مدل تثبیت‌شدهٔ BNPL](../../../pkg/core/model/signing_scope.go) سیاست داخلی و [حاکمیت Agreement](../../architecture/agreement-governance.md) قفل و نگهداری تاریخچه را مشخص می‌کنند. Permission پنل به تنهایی اختیار امضا نیست. Acceptance Context باید actor/resolved party و سند/version دقیق را پیوند دهد، بدون افشای جزئیات خصوصی. replay با همان idempotency key محتوای تازه یا صلاحیت تازه نسازد؛ فقدان/ابطال مدرک پذیرش جدید را منع می‌کند، نه servicing سند معتبر قبلی. پذیرش مشترک: چند امضاکننده در صورت نیاز، هم‌زمانی ابطال و پذیرش، برخورد شناسهٔ tenant/context و بازیابی مدرک قدیمی. [Phase 3 review](../../delivery/phase-3-independent-review.md).

**Merchant Product Onboarding:** `external_subject_id` در MerchantProfile
مرجع تحت مالکیت Identity است، جدا از `external_merchant_id` متعلق به Merchant
و `id` داخلی BNPL. Subject اپراتور فقط Actor است. تا تأیید قرارداد مرجع و
کاردینالیتی نگاشت، مقدار MerchantProfile از مدیر فعلی، UUID مشترک یا مقدار
حدسی پر/مقایسه نشود و برای Authorization استفاده نشود. درستی نگاشت، تغییر
نسخه و ابطال را با Merchant تأیید کنید. اختیار امضا جدا از Workspace و از
همان مرجع قانونیِ تعریف‌شده بررسی می‌شود؛ RPC تازه تأیید نشده است.
[MERCHANT-003](../merchant/README.md#merchant-003).

### مرحلهٔ دوم لینک شعبه

Subject احرازشده همچنان عامل عملیات است. `external_outlet_id` از
Merchant می‌آید و هیچ‌یک به دیگری تبدیل نمی‌شوند. ادامهٔ Checkout
تاریخی با همان مالک قبلی است و claim جدیدی اضافه نشده است.

### Merchant Reference رسمی: انتساب حقوقی در برابر اختیار امضا

در مرحلهٔ سوم، `external_subject_id` از `contracting_subject_id` پاسخ Merchant به دست می‌آید؛ Subject کاربر پنل یا امضاکننده جایگزین آن نیست. تطبیق مدرک حقوقی در زوج Merchant/Subject مستقل از احراز اختیار امضاست. قرارداد رسمی احراز اختیار امضا، کاردینالیتی/تغییر و ابطال نگاشت و رویهٔ تغییر طرف قرارداد برای Production همچنان بازند. [رجیستر](../merchant/reference-v1-contract-register.md).

### پیگیری IDENTITY-003 پس از بازبینی داخلی

شناسهٔ Subject طرف قرارداد از مرجع Merchant و شناسهٔ actor از نشست احراز‌شده می‌آیند؛ تطابق طرف قرارداد جایگزین کنترل اعتبار و دامنهٔ اختیار امضای actor نیست. قرارداد مرجع اختیار امضا و سازوکار احراز signatory همچنان بازند؛ هیچ Proto برای Identity فرض نشده است.

**پیگیری MO-R06-A در IDENTITY-003:** کهنگی نمای محلی، تغییر Subject یا
ابطال اختیار امضا را اثبات نمی‌کند. در قرارداد آتی اختیار امضا و سیاست گذار
طرف حقوقی باید بررسی شود که مدرک اختیار به Subject معتبرِ طرف قرارداد پیوند
دارد و خودکار برای Subject جدید ارث نمی‌رسد. این الزام باز است و این
اصلاح آن را پیاده‌سازی نمی‌کند.
