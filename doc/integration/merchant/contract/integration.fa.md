# قواعد یکپارچه‌سازی Merchant و BNPL

> **سند تاریخی:** تعریف‌های قدیمی Participation، اظهارنامه، callback و READY در این بسته دیگر قرارداد اجرایی BNPL نیستند. فایل‌ها برای سابقه نگه‌داری شده‌اند؛ از آن‌ها برای ساخت Consumer، تغییر Proto یا Cutover استفاده نکنید. [راهنمای جاری](../README.md).

## مالکیت و دروازه‌ها
- **Identity** مرجع کاربر، Context و Membership جاری است؛ **Merchant** مرجع اطلاعات، مدارک و تصمیم پذیرندگی، وضعیت تجاری، شعبه، نگاشت Workspace و scope شعبه است. **BNPL** مرجع حساب اعتباری، سیاست اعتباری، Terminal، API Key، Checkout، گزارش مالی BNPL و ارتباط با Financial Core است.
- پس از تأیید حقوقی و هویتی پرونده در Merchant، اگر پذیرنده BNPL را انتخاب کرده است یک Participation ایجاد می‌شود. ساخت حساب BNPL نیازمند درخواست هنوز معتبر و اظهارنامهٔ کامل و مورد قبول BNPL است. به فعال بودن Workspace، مدیر، شعبه، Terminal، Financial یا فروش وابسته نیست. بدون اظهارنامه ایجاد حساب ممنوع است. یک حساب BNPL برای `merchant_id`؛ یک درخواست مشارکت برای `merchant_id + business_line_code`. retry و درخواست هم‌زمان نباید حساب یا Participation دوم بسازند.
- `READY` فقط آمادگی حساب BNPL است. مرچنت و مدیر، مجوز مؤثر BNPL و فعال‌بودن شعبه جداگانه کنترل می‌شوند. سیاست مبلغ، مدت و اعتبار در BNPL و در سطح Merchant است؛ Terminal و تعلق Outlet به Merchant جدا بررسی می‌شوند. شعبهٔ صرفاً آماده‌سازی سفارش یا کانال آنلاینِ فاقد احراز لازم، محل فروش مجاز نیست.
- Reference صرفاً در شبکهٔ خصوصی است. `GetOutlet` تعلق `merchant_id + outlet_id` را چک می‌کند؛ اگر تعلق نداشت `NOT_FOUND`. `ListMerchantOutlets` پیش‌فرض ۵۰ و سقف ۱۰۰، صفحه‌بندی opaque مقید به Merchant و ترتیب ثابت بر اساس `outlet_id` دارد. برای Checkout از GetOutlet جاری استفاده کنید. حضور می‌تواند فیزیکی، آنلاین یا هر دو باشد. `order_preparation_only` مستقل از حضور است و در صورت true، هر دو مجوز BNPL بسته‌اند. برای تمام نقاط فروش فقط `outlet_id` مبناست؛ جزئیات نسخه‌ها در `reference.fa.md` است.
- Reference دو حکم Merchant می‌دهد: `terminal_setup_allowed` برای شعبهٔ فروش متعلق به Merchant، حساب BNPL آماده، اختیار مؤثر خط و شرایط لازم Merchant/شعبه (رد برای تعلیق، بسته بودن، محل غیرقابل فروش یا نبود شاهد لازم)؛ `new_checkout_allowed` علاوه بر این‌ها به فعال بودن تجاری Merchant، فعال بودن عملیاتی Outlet و فعال بودن BNPL برای همان Outlet نیاز دارد. خودِ Terminal، کلید، شرایط اعتباری و مالی مجاز برای همان عملیات را BNPL جدا می‌سنجد. Setup نباید به ساخته‌شدن همان Terminal وابسته باشد. blockerهای اولیه: `merchant_inactive`، `merchant_suspended`، `merchant_closed`، `bnpl_not_ready`، `bnpl_not_enabled`، `outlet_inactive`، `outlet_suspended`، `outlet_closed`، `outlet_not_eligible`، `outlet_bnpl_not_enabled`. اگر نتیجه یا فیلد غایب/نامعتبر بود، اجازه صادر نشود. از دسترس خارج شدن Reference یا تعلیق باید خرید **جدید** را ببندد؛ بازپرداخت یا لغو قراردادهای موجود به وضعیت جاری فروش گره نخورد.
- پاسخ Reference اختیار اتمیک برای نوشتن در بانک BNPL نیست. در تصمیم نهایی خرید، نزدیک به commit وضعیت جاری را دوباره بررسی کنید؛ رویداد را برای ابطال سریع cache استفاده کنید. اگر کسب‌وکار تضمین هم‌زمانی سخت‌تر برای تعلیق و commit می‌خواهد، به قرارداد جدا برای fencing نیاز است.

## اظهارنامه و دو شمارنده
`max_amount_minor` عدد صحیح مثبت در کوچک‌ترین واحد پول، حداکثر `9223372036854775807` به‌علت نوع ذخیره‌سازی Merchant؛ `max_tenure_months` عدد صحیح مثبت حداکثر `2147483647`. `currency` دقیقاً سه حرف بزرگ لاتین؛ ارزهای پذیرفتنی، سقف و مدت مجاز در BNPL تعریف می‌شوند. بدون تبدیل ریال/تومان ضمنی. در JSON نمایشی Proto، int64 و uint64 رشتهٔ ده‌دهی‌اند؛ در endpoint REST اصلاح، مقادیر OpenAPI همین بسته عدد صحیح‌اند و کلاینت نباید آن‌ها را از عدد اعشاری جاوااسکریپت با دقت ناکافی عبور دهد.

`declaration_revision` متعلق به Merchant و `owner_version` متعلق به BNPL است. درخواست کامل از revision 1 شروع می‌شود؛ 0 یعنی اظهارنامهٔ کامل موجود نیست. `GET` gRPC مقدار جاری، نسخه، وضعیت پرونده و اظهارنامه را برمی‌گرداند. اگر event عقب‌تر است، بدون اثر رد شود؛ اگر جلوتر است GET با backoff تکرار شود؛ عدم تطابق شناسه‌ها یا business line نتیجهٔ معتبر نیست. تا زمانی که نسخهٔ جاری را نگرفته‌اید، حساب نسازید یا تصمیم را callback نکنید.

اصلاح فقط در `CHANGES_REQUESTED` (یا تکمیل اولیه وقتی `REQUESTED` و revision=0) برای صاحب Workspace با scope سراسری ALL_OUTLETS و مجوز merchant:enrollment:manage:merchant. تصحیح تجاری معمول بعد از `READY` خارج از قرارداد این endpoint است. اصلاح در یک تراکنش Merchant با `command_id` و `expected_declaration_revision`: همان request، افزایش revision، حفظ owner_version، ثبت تاریخچه، بازگشت به `REQUESTED`، پاک‌شدن issues جاری و outbox جدید. replay همان فرمان/بدنه وضع جاری را برمی‌گرداند؛ شناسهٔ تکراری با بدنهٔ مختلف conflict. callback باید همان revision بررسی‌شده را ارسال کند (فقط در revision=0 می‌تواند غایب باشد). اختلاف revision حتی با owner_version بزرگ‌تر باید بدون تغییر وضعیت رد شود.

در revision صفر، تا وقتی Snapshot جاری همان revision را نشان می‌دهد، حساب نسازید و فقط `CHANGES_REQUESTED` پایدار با حداقل یک Issue `code=required` و کلید فیلد ناقص گزارش دهید. اگر Snapshot هیچ اطلاعات جزئی برای تشخیص فیلد ناقص ندارد، هر سه فیلد را به‌عنوان موارد لازم برای تکمیل گزارش کنید. گزارش نمونه revision صفر را صریح می‌فرستد. اگر اصلاح در همین فاصله commit شود، Merchant گزارش نسخهٔ قدیمی را رد می‌کند. اصلاح همان request را با revision جدید و event_id تازه منتشر می‌کند.

## وضعیت‌ها و Callback
| مبدأ | مقصد مجاز |
|---|---|
| REQUESTED | UNDER_REVIEW، CHANGES_REQUESTED، ACCEPTED، PROVISIONING، REJECTED |
| UNDER_REVIEW | CHANGES_REQUESTED، ACCEPTED، PROVISIONING، REJECTED |
| CHANGES_REQUESTED | REQUESTED فقط با اصلاح موفق Merchant؛ REJECTED با تصمیم BNPL |
| ACCEPTED | PROVISIONING، CHANGES_REQUESTED، REJECTED |
| PROVISIONING | READY، CHANGES_REQUESTED، REJECTED |
| READY | SUSPENDED |
| SUSPENDED | READY فقط با اقدام صریح بازفعال‌سازی و احراز مجدد اختیار؛ خرید تا احراز کامل بسته |
| REJECTED | نهایی؛ بازگشایی خودکار یا ایجاد حساب دوم مجاز نیست |

جدول بالا برای اظهارنامهٔ کامل است؛ قاعدهٔ revision صفر استثنای مشخص آن است. مدل ماشین‌خوان در `state-machine.json` آمده است. UNDER_REVIEW و ACCEPTED اختیاری‌اند. وضعیت یکسان با نسخهٔ بالاتر فقط برای به‌روزرسانی معتبر همان snapshot و با همان قیود مجاز است. CHANGES_REQUESTED باید حداقل یک issue قابل اقدام داشته باشد؛ هر issue `field/code/message` پایدار و بدون دادهٔ حساس؛ برای مبلغ/ارز/مدت از کلیدهای همین اظهارنامه استفاده شود. READY نیازمند اظهارنامهٔ کامل و `external_account_reference` opaque غیرمحرمانه و پایدار است. SUSPENDED همان مرجع حساب را حفظ می‌کند. `credential_management_owner` از Merchant در snapshot خوانده می‌شود؛ اختیار واقعی صدور/چرخش/لغو کلید با BNPL است.

BNPL `owner_version` را از 1، افزایشی و پایدار در سطح request تولید می‌کند؛ revision جدید آن را reset نمی‌کند. هر Callback با `event_id` و بدنهٔ ثابت تا رسید قطعی retry می‌شود. گزارش نسخهٔ پایین‌تر روی همان revision وضعیت جاری را عوض نمی‌کند؛ نسخهٔ برابر با محتوای متفاوت conflict است. همان event با بدنهٔ متفاوت conflict است. snapshot نسخهٔ جلوتر فقط با گذار مجاز از وضعیت جاری اعمال می‌شود؛ BNPL callbackها را برای هر درخواست به ترتیب پایدار بفرستد و در conflict، snapshot را دوباره بخواند؛ فاصلهٔ نسخه نباید گذار غیرمجاز را دور بزند. ارسال callback و persist کردن نتیجهٔ BNPL از durable outbox استفاده کند، نه حافظهٔ پردازش. خطا یا timeout به معنای اعمال نشدن عملیات نیست.

## انتقال و خطا
- mTLS با CA و hostname معتبر. URI SAN هدف `spiffe://parstis/service/bnpl`، پس از هماهنگی تیم زیرساخت. Merchant caller واقعی از گواهی، مجوز RPC، business line برابر `bnpl` و تعلق درخواست را بررسی می‌کند. هویت Gateway مجوز Participation ندارد و گواهی BNPL مجوز فراخوانی Workspace انسانی ندارد. از header یا actor پیام Kafka برای هویت workload استفاده نشود. گواهی، CA، مسیر شبکه، ACL و هویت دقیق را جدا از این ZIP و از مسیر امن تحویل می‌دهیم؛ هنوز provision نشده‌اند.
- برای Participation از `google.rpc.Status` / `grpc-status-details-bin` و `google.rpc.ErrorInfo.domain=parstis.merchant.participation.v1` استفاده کنید. Reference دامنهٔ `parstis.merchant.reference.v1` را دارد. raw exception، اطلاعات شخصی، OTP و کلید به error اضافه نشود.

| gRPC status | مثال reason یا رفتار | اقدام Client |
|---|---|---|
| INVALID_ARGUMENT | business_line.invalid_request؛ در صورت امکان google.rpc.BadRequest | اصلاح ورودی؛ retry کور ممنوع |
| UNAUTHENTICATED / PERMISSION_DENIED | هویت یا مجوز RPC معتبر نیست؛ ممکن است TLS قبل از RPC شکست بخورد | تنظیم هویت/PKI/ACL، بدون retry کور |
| NOT_FOUND | business_line.request_not_found، یا موجودیت نامعتبر در Reference | GET و تطبیق شناسه/مالکیت؛ حساب نسازید |
| FAILED_PRECONDITION | business_line.declaration_revision_conflict، business_line.version_conflict، business_line.event_identity_conflict، business_line.request_not_active، business_line.invalid_transition | خواندن snapshot معتبر و رفع conflict؛ retry همان payload کور نیست |
| UNAVAILABLE / DEADLINE_EXCEEDED | وابستگی موقتاً پاسخ نمی‌دهد یا نتیجه نامعلوم است | backoff با jitter و deadline؛ callback با همان event/body |
| INTERNAL | خطای غیرمنتظره، بدون جزئیات داخلی | ثبت و ارجاع؛ retry محدود فقط با سیاست عملیاتی |

## پنل و استقرار
Gateway JWT و audience را اعتبارسنجی می‌کند؛ هدرهای هویتی ورودی حذف می‌شوند. برای هر مسیر محافظت‌شده resolve جاری Workspace لازم است، رو به Merchant فقط از Gateway مورد اعتماد، با mTLS و proof؛ سپس `x-auth-merchant-id`، `x-auth-outlet-scope` و `x-auth-outlet-ids` در کنار subject/context/membership/tenant/permissions معتبر به BNPL تزریق شوند. قالب الزامی هر سه هدر و ماتریس دسترسی در `gateway.fa.md` آمده است. لیست همیشه JSON Array است؛ `ALL_OUTLETS` با `[]` و `SELECTED_OUTLETS` با فهرست UUIDها (یا `[]` برای هیچ شعبه). نبود/نامعتبر بودن scope یا خطای resolver یعنی منع. BNPL مجوز همان عملیات و scope را داخل query اعمال می‌کند. عملیات سراسری مثل تنظیمات کل Merchant نیاز به ALL_OUTLETS صریح و permission همان عملیات دارد. direct access به BNPL نباید بتواند هدرها را جعل کند. قالب هدر جدید هدف Adapter است، نه ادعای فعال بودن در Envoy فعلی.

پذیرش مشترک: ۱) ایجاد یک حساب با event تکراری و دو پردازش هم‌زمان؛ ۲) اصلاح بعد از CHANGES_REQUESTED، callback قدیمی، و retry بعد از restart؛ ۳) رد گواهی، business line و workspace نامجاز؛ ۴) رد خرید روی شعبهٔ غیرمجاز یا معلق و ادامهٔ بازپرداخت قدیمی؛ ۵) رد هدر جعلی و اثر لغو Membership/Scope؛ ۶) REF/Lifecycle بدون رجوع به snapshot قدیمی هنگام تعلیق. تست با دادهٔ مصنوعی در Dev و بدون بازکردن فروش واقعی انجام شود.
