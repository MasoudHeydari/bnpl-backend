# هماهنگی BNPL با Gateway

Gateway توکن را اعتبارسنجی، هدرهای اعتماد دریافتی از مشتری را حذف و هدرهای معتبر را برای مسیرهای مجاز تزریق می‌کند. خواندن کمیسیون و تسویه در زیر از route واقعی Gin استخراج شده؛ وجود route و Permission در BNPL اثبات ثبت در Issuer، grant یک operator یا استقرار Gateway نیست.

<a id="gateway-001"></a>

## GATEWAY-001: Trusted Auth و Merchant Workspace
**فاز:** ۳–۶ · **اولویت:** حیاتی · **وضعیت:** `integration_pending` · **مانع Production:** برای پنل‌ها بله.

قرارداد موجود: `x-auth-subject-id` برای Actor، `x-auth-tenant-id`، `x-auth-context-id` و `x-auth-permissions` برای فضای اعتماد. Merchant workspace از `ResolveMerchantWorkspace` و `x-auth-merchant-id`، `x-auth-outlet-scope` و `x-auth-outlet-ids` می‌آید؛ نمونهٔ مجاز فقط پس از resolve: `x-auth-outlet-scope: ALL_OUTLETS` و `x-auth-outlet-ids: []`. Scope منتخب/خالی، داده منقضی، هدر چندمقداری یا هدر ادعایی مرورگر نباید به All تبدیل شود. هدر workspace جای Permission، مالکیت Contract و SigningAuthority نیست. تکرار یک درخواست نباید امکان استفاده از workspace یا actor قبلیِ غیرمجاز بدهد. تست مشترک: دسترسی cross-merchant/tenant، `SELECTED_OUTLETS` روی گزارش‌های merchant-wide و حذف headerهای جعلی. مراجع: [Gateway workspace](../../integration/merchant/contract/gateway.fa.md)، [Proto resolve workspace](../../../proto/merchant/workspace/access/v1/merchant_workspace_access.proto)، [پیکربندی Envoy](../../../deploy/gateway/hamravesh/envoy/envoy.yaml).

### Merchant Product Onboarding

| مسیر | Permission | Scope |
|---|---|---|
| `GET /api/v1/merchant/financing-eligibilities` | `bnpl:merchant:financingeligibilities:read:merchant` | Workspace معتبر؛ دادهٔ اختصاصی فقط برای `ALL_OUTLETS` |
| `GET /api/v1/merchant/purchase-channel-eligibilities` | `bnpl:merchant:purchasechanneleligibilities:read:merchant` | Workspace معتبر؛ دادهٔ اختصاصی فقط برای `ALL_OUTLETS` |
| `GET /api/v1/merchant/participation/status`؛ `GET /api/v1/merchant/participation-requests` و جزئیات | `bnpl:merchant:participations:read:merchant` | `ALL_OUTLETS` |
| `POST /api/v1/merchant/participation-requests` | `bnpl:merchant:participations:submit:merchant` | `ALL_OUTLETS` |

این مسیرها JWT می‌خواهند. Subject، هدف تجاری و Scope از هم جدا هستند.
هیچ header یا grant جدیدی تأیید نشده است. Resolve فضای کاری، حذف هدر ورودی،
عدم دسترسی مستقیم به BNPL و پذیرش Issuer در محیط مشترک همچنان بازند؛ معافیت
عمومی Resolve لینک و مرزهای Terminal/Hosted تغییر نمی‌کنند.

<a id="gateway-002"></a>

## GATEWAY-002: خواندن Commission/Settlement و Agreement
**فاز:** ۳/۴ · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای این مسیرهای پنل بله.

| مسیر BNPL | Permission واقعی | شرط اضافی |
|---|---|---|
| `GET /api/v1/admin/contracts/{contract_id}/merchant-commission` | `bnpl:merchantcommissions:read:any` | نقش Admin معتبر |
| `GET /api/v1/admin/contracts/{contract_id}/merchant-settlement-plan` | `bnpl:merchantsettlements:read:any` | نقش Admin معتبر |
| `GET /api/v1/merchant/contracts/{contract_id}/commission` | `bnpl:merchantcommissions:read:merchant` | `ALL_OUTLETS` و مالکیت Merchant |
| `GET /api/v1/merchant/contracts/{contract_id}/settlement-plan` | `bnpl:merchantsettlements:read:merchant` | `ALL_OUTLETS` و مالکیت Merchant |
| `GET /api/v1/merchant/agreements/{agreement_id}/document` | `bnpl:agreements:read:merchant` | `ALL_OUTLETS` و دامنه مالک |
| `POST /api/v1/merchant/agreements/{agreement_id}/accept` | `bnpl:agreements:accept:merchant` | `ALL_OUTLETS` و اختیار امضای معتبر |
| `GET /api/v1/admin/agreements` | `bnpl:agreements:read:any` | نقش Admin معتبر |
| `POST /api/v1/admin/agreements/generate` | `bnpl:agreements:manage:any` | نقش Admin معتبر |

Gateway و Identity باید route ownership و grantهای کمینه را تأیید کنند. HTTP بدون Auth یا بدون Permission پذیرفته نشود؛ خواندن replay مکانیزم mutation ایجاد نمی‌کند و فرمان امضا در BNPL با همان actor، سند و فرمان باید همان نتیجه را بازگرداند. آزمون grant تفکیکی Commission و Settlement، محروم‌کردن Outlet واحد، و امضای نامعتبر حتی با Permission مثبت انجام شود. منابع: [مالی](../../../pkg/adapter/restful/gin/merchantsettlementrs/resource.go)، [Agreement](../../../pkg/adapter/restful/gin/agreementrs/resource.go)، [کاتالوگ](../../../pkg/core/permission).

<a id="gateway-003"></a>

## GATEWAY-003: BusinessPartner، Actor و مسیرهای مجاز
**فاز:** ۲–۴ · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای عملیات BusinessPartner بله.

| مسیر BNPL | Permission واقعی |
|---|---|
| `GET /api/v1/admin/business-partners/{business_partner_id}/obligations` | `bnpl:businesspartners:read:any` |
| `GET /api/v1/business-partners/{business_partner_id}/obligations` | `bnpl:obligations:read:businesspartner` |
| `POST /api/v1/business-partners/{business_partner_id}/contracts/{contract_id}/installments/{installment_id}/pay` | `bnpl:payments:start:businesspartner` |
| `POST /api/v1/admin/business-partners/{business_partner_id}/agreements/{agreement_id}/accept` | `bnpl:agreements:accept:businesspartner` |

نمونه actor همان Subject معتبر است، `{id}` BusinessPartner داخلی مرجع path است، external org و اختیار اپراتور در BNPL کنترل می‌شوند؛ payer مجاز بودن با debtor بودن یکی نیست. هدر جدید BusinessPartner حدس زده نشده است. تکرار همان پرداخت به یک Attempt معتبر ختم شود، تغییر payload نباید خطای نامعلوم ایجاد کند. با مجوز درست ولی FC نگاشت‌نشده اثر مالی رخ نمی‌دهد. پذیرش: Admin مجاز، اپراتور مجاز از واحد مربوط، اپراتور سازمان دیگر و revoked authority؛ [BusinessPartner routes](../../../pkg/adapter/restful/gin/businesspartnerrs/resource.go)، [FC-007](../financial-core/README.md#fc-007).

<a id="gateway-004"></a>

## GATEWAY-004: مرز Hosted، Terminal، Payment Link و Policy Maker

**فاز ۵:** مسیر Partner همچنان با Terminal معتبر و کانال تعیین‌شده از سرور کار می‌کند. Hosted Online/POS روی توکن و OTP موجود است؛ Payment Link روی احراز مشتری باقی می‌ماند. این وضعیت فاز ۵ است؛ مسیر محدود ادامهٔ فاز ۶ در ادامه آمده است. تست مشترک باید سرویس‌های سه کانال و رفتار در تغییر کانال سفارش تکراری را جداگانه تأیید کند.
**فاز:** ۱ و موارد ثبت‌شدهٔ ۵/۶ · **اولویت:** بالا · **وضعیت:** `integration_pending` · **مانع Production:** برای مسیرهای مربوط بله.

- `/api/v1/partner/checkout-sessions/**` از هویت Terminal استفاده می‌کند. کاتالوگ BNPL برای create/read به‌ترتیب `bnpl:checkoutsessions:create:merchant` و `bnpl:checkoutsessions:read:merchant` می‌خواهد؛ هدرهای ادعایی actor جای credential ترمینال پذیرفته نیست. Hosted با token و OTP تک‌مصرف، نه ارث از هویت Terminal.
- `GET/POST /api/v1/merchant/payment-links` به‌ترتیب `bnpl:merchantpaymentlinks:read:merchant` و `bnpl:merchantpaymentlinks:manage:merchant` و workspace می‌خواهند. `GET /api/v1/payment-links/{payment_link_token}` عمومی است؛ Gateway در صورت client-bucket فعال، `x-internal-payment-link-proxy-proof` را خودش تزریق می‌کند. مقدار در سند/Log ثبت نشود.
- Policy Maker فقط برای نقش‌های Admin با `bnpl:policies:read:any`، `bnpl:policies:manage:any`، `bnpl:policies:publish:any`، `bnpl:policies:activate:any` ثبت شود؛ هیچ نسبت‌دادن grant جدید خارج از کاتالوگ.
- پذیرش: route table واقعی، نفی نشت هویت یا redirect به مسیر قدیمی، token rotate با همان فرمان idempotent، replay و proof نامعتبر؛ تست مجوزهای عملیات Policy جدا. منابع [Checkout routes](../../../pkg/adapter/restful/gin/checkoutsessionrs/resource.go)، [Payment Link routes](../../../pkg/adapter/restful/gin/merchantpaymentlinkrs/resource.go)، [Policy Maker](../../architecture/policy-maker.md).

**فاز ۶، مسئول Gateway/زیرساخت:** معافیت JWT فقط برای **`GET /api/v1/payment-links/{payment_link_token}` با یک جزء مسیر** است. POST ساخت nested با `bnpl:checkoutsessions:start:self`، GET مالک (nested یا `/api/v1/payment-links/checkout-sessions/{checkout_session_token}`) با `bnpl:checkoutsessions:read:self` و PUT selection / POST confirm با `bnpl:checkoutsessions:start:self` و JWT مشتری محافظت شوند. برای خرید Payment Link، گیت‌وی Subject تأییدشده را تزریق می‌کند؛ claim موبایل لازم نیست و هدر موبایل ارسالیِ مشتری حذف می‌شود. مدیریت، rotate/revoke/history با کدهای Merchant بالا، workspace واقعی و دامنهٔ Outlet کنترل شوند؛ `SELECTED_OUTLETS=[]` به معنی همهٔ شعب نیست.

هدرهای قابل جعل `x-auth-*` و client/proof در مرز ورودی حذف یا overwrite شوند. `x-internal-payment-link-client-ip` از زنجیرهٔ proxy معتمد با IP canonical و `x-internal-payment-link-proxy-proof` از secret هماهنگ بیاید. IP خروجی load balancer لزوماً IP مشتری نیست. توکن‌ها در مسیر access/trace/analytics حتی continuation redacted باشند. قبل از عرضه، کنترل ingress کلی، نبود ingress مستقیم BNPL، topology واقعی و JWT روی همهٔ مسیرهای غیرعمومی با Gateway نصب‌شده اثبات شوند. Resolve در نبود proof معتبر یا شکست شمارنده به ۵۰۳، و در عبور از سقف به ۴۲۹ با `Retry-After` می‌رسد. [مسیرهای مشتری](../../../pkg/adapter/restful/gin/paymentlinkrs/resource.go)، [Envoy محیط هدف](../../../deploy/gateway/hamravesh/envoy/envoy.yaml) و [INFRA-002](../infrastructure/README.md#infra-002). آزمون محلی Envoy شاهد استقرار، grant، CORS یا topology واقعی نیست.

**شاهد محلی فاز ۶:** بررسی تنظیمات Envoy لوکال و Hamravesh نشان داد فقط Resolve عمومی است و هدرهای داخلی در مرز ورودی بازنویسی می‌شوند. Redis واقعی و پاسخ HTTPِ `Retry-After` جداگانه در لوکال آزموده شدند. منشأ IP مشتری در زنجیرهٔ واقعی، منع دسترسی مستقیم به BNPL، تزریق proof در استقرار مشترک و ظرفیت HTTP هنوز به آزمون محیط هدف نیاز دارند. وضعیت پذیرش تغییر نکرده است.

### مرحلهٔ دوم: محدودهٔ شعبه در لینک پرداخت

قواعد JWT، Workspace، دامنهٔ Outlet و مسیر عمومی بدون تغییرند. شناسهٔ
شعبه در صدور، مرجع Merchant است؛ Gateway نباید Presence جدا، claim جدید
یا هدر ابداعی برای آن تزریق کند. پذیرش ورودی واقعی محیط تولید جداگانه است.

### پیگیری GATEWAY-001 پس از بازبینی داخلی

کنترل انتساب و حصار نسخه در مصرف‌کنندهٔ BNPL انجام می‌شود و جای Merchant Workspace معتبر یا اختیار امضاکننده را نمی‌گیرد. route، header و grant تازه‌ای تعریف نشده است. Workspace زنده و اعطای مجوز در Gateway احراز نشده‌اند.

### اصلاح لاگ دسترسی Envoy در GATEWAY-004

در Hamravesh جایگزینی مسیر امن با مسیر خام، URL کامل و Referer فاصله‌ای در حفاظت ایجاد کرده بود؛ لوکال هم کد لینک کوتاه را در مسیر می‌گذاشت. در هر دو فایل، لاگ عمومی فقط برچسب ثابت و بدون query می‌گیرد و درخواست حساس، مبهم یا بدون متادیتا وارد قالب محدودِ بدون مسیر می‌شود. لاگ محدود ثبت‌نام پذیرنده، پرداخت و OIDC حفظ و شنوندهٔ خصوصی OIDC همچنان بدون access log است. اعتبارسنجی واقعی Envoy 1.40.2 در هر دو تنظیم و بررسی ۳۰ رکورد runtime با دادهٔ کاملاً ساختگی پاس شدند؛ هیچ رازی در stdout دیده نشد. مسیرها، JWT، مجوز، rewrite و اتصال سرویس‌ها تغییر نکردند. [شواهد و محدودیت‌ها](../../delivery/envoy-access-log-security-remediation.fa.md).


### پیکربندی ماژولار Hamravesh در GATEWAY-004

منابع قابل ویرایش فقط برای خروجی Hamravesh این ریپو زیر deploy/gateway/config قرار دارند. Gateway مالک سیاست مشترک لاگ امن، JWT/CORS و ترتیب قطعه‌ها است؛ سرویس‌های BNPL، Merchant، Identity، Financial Core، Customer و Location قطعه‌های مربوط به خود را نگه می‌دارند. شنوندهٔ OIDC خصوصی همچنان فقط loopback و بدون لاگ دسترسی است. مقایسهٔ کامل سند Envoy با مبنا هیچ اختلاف معنایی نداشت. Local و مالکیت تنظیمات بیرونی platform-infra دست‌نخورده‌اند. [راهنمای رندر و کنترل](../../../deploy/gateway/README.md).
