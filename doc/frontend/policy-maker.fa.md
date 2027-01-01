# پنل مدیریت سیاست‌های تجاری BNPL

## محدوده نسخه فعلی

این سند APIهای Policy Maker را پس از پچ تکمیلی فاز یک توصیف می‌کند. خانواده‌های `merchant_provisioning`، `checkout`، `initial_credit_limit`، `collections` و `repayment_reminder` در Registry معرفی شده‌اند. فرم‌ها باید فقط از Schema و Scopeهای اعلام‌شده توسط Backend ساخته شوند. تعریف اعتبارهای جدید و مدیریت BusinessPartner در فازهای بعدی است.

هر خانواده یک روش ترکیب (`composition`) دارد که توسط Backend در کد تعیین می‌شود و ادمین نمی‌تواند آن را انتخاب یا تغییر دهد. مقدار آن فقط‌خواندنی است و در پاسخ `GET /admin/policies/families` می‌آید. هر پنج خانواده فعلی `first_match` هستند. مقادیر `collect_matches` و `deny_overrides` در Backend پیاده‌سازی شده‌اند اما هنوز هیچ خانواده ثبت‌شده‌ای از آن‌ها استفاده نمی‌کند؛ UI باید با مقدار ناشناخته نیز بدون خطا کار کند و آن را فقط نمایش دهد.

## دسترسی‌ها

تمام مسیرها زیر `/api/v1` و پشت Gateway هستند. هویت و Permission از Context معتبر استخراج می‌شود. هیچ Actor ID در Body ارسال نمی‌شود.

| Permission | کاربرد |
| --- | --- |
| `bnpl:policies:read:any` | مشاهده تعاریف، نسخه‌ها، Schema و تخصیص‌ها |
| `bnpl:policies:manage:any` | ساخت و ویرایش Draft، اعتبارسنجی و شبیه‌سازی |
| `bnpl:policies:publish:any` | تصویب و انتشار |
| `bnpl:policies:activate:any` | فعال‌سازی، زمان‌بندی و انقضا |

انتشار توسط سازنده یا هر یک از ویرایشگران موفق Draft مجاز نیست. Identity و FC باید Permissionهای جدید را در کاتالوگ خود ثبت کنند.

## APIها

| Method | Path |
| --- | --- |
| GET | `/admin/policies/families` |
| POST | `/admin/policies/families/{family_code}/validate` |
| POST | `/admin/policies/families/{family_code}/simulate` |
| GET/POST | `/admin/policies` |
| GET | `/admin/policies/{policy_id}` |
| GET/POST | `/admin/policies/{policy_id}/versions` |
| GET/PUT | `/admin/policies/{policy_id}/versions/{policy_version_id}` |
| POST | `/admin/policies/{policy_id}/versions/{policy_version_id}/publish` |
| GET/POST | `/admin/policies/assignments` |
| PUT | `/admin/policies/assignments/{assignment_id}/expiration` |
| POST | `/admin/policies/assignments/reorder` |

پاسخ مطابق envelope معمول پروژه است؛ `meta.code` برای خواندن `POLICY_RETRIEVED` و برای تغییر `POLICY_CONFIGURED` است. لیست‌ها `limit` بین ۱ تا ۱۰۰ و cursor انحصاری `after_id` برای Policy و Assignment و `after_version` برای Version دارند. UUIDهای ساخت را کلاینت یک بار تولید کند و در Retry همان UUID و Body را بفرستد؛ پاسخ Conflict را به‌عنوان موفقیت فرض نکند. Body فقط JSON و حداکثر ۹۶ KiB است.

## فرایند ساخت پالیسی

1. از `GET /admin/policies/families`، `code`، `schema`، `facts`، `scopes`، `composition`، `schema_version` و `evaluator_version` دریافت شود. فرم را براساس Schema همان خانواده نمایش دهید. `composition` یکی از `first_match`، `collect_matches` یا `deny_overrides` است و فقط برای نمایش و راهنمای کاربر استفاده می‌شود؛ در هیچ درخواست ایجاد، ویرایش، تخصیص یا Reorder ارسال نمی‌شود.
2. تعریف پایدار پالیسی را ایجاد کنید. سپس Draft با UUID مستقل و شماره نسخه مثبت بسازید.
3. پیش از انتشار `validate` و `simulate` را صدا بزنید؛ شبیه‌سازی داده مالی واقعی یا Decision ایجاد نمی‌کند و هیچ چیزی در پایگاه داده یا Financial Core نمی‌نویسد.
4. برای ویرایش Draft مقدار `expected_revision` آخرین پاسخ و `command_id` یکتا را ارسال کنید. نسخه منتشرشده قابل ویرایش نیست؛ نسخه جدید بسازید.
5. انتشار با `command_id`، `expected_revision` و `reason` انجام می‌شود. انتشار به تنهایی پالیسی را فعال نمی‌کند.
6. نسخه منتشرشده را با Assignment دارای `priority` و بازه زمانی فعال کنید. Scopeهای معتبر در فیلد `scopes` هر خانواده اعلام می‌شوند. `global` با `subject_id: "*"`، مالک اعتبار/پذیرنده با UUID داخلی و گروه با `code` مشخص می‌شود. بازه زمانی UTC/RFC3339، نیمه‌باز و بدون بازنویسی تاریخچه است. زمان شروع را با فرصت کافی در آینده تعیین کنید.

### نمونه تعریف

```json
{
  "policy_id": "4c2552ae-e4ac-4f69-8e56-2da41da1dad0",
  "family_code": "merchant_provisioning",
  "code": "standard_merchant",
  "name": "شرایط استاندارد پذیرندگی"
}
```

### نمونه ساخت نسخه

```json
{
  "policy_version_id": "a28e5a84-ab43-4af6-9aa4-e324ad9895ee",
  "version": 1,
  "configuration": {
    "max_amount_minor": 5000000000,
    "max_tenure_months": 12,
    "enable_installments": true,
    "enable_monthly": false
  },
  "conditions": null
}
```

مقادیر بالا فقط نمونه تنظیمات‌اند؛ نرخ یا سقف پیش‌فرض Production نیستند. مبلغ به ریال و integer است. `null` برای شرایط به معنی Match بدون شرط است. مثال شرط:

```json
{"all":[{"field":"declaration.max_tenure_months","operator":"lte","value":12}]}
```

فقط Factهای اعلام‌شده و عملگرهای سازگار با نوع آن‌ها قابل انتخاب هستند. Predicate منطبق تنها پالیسی را انتخاب می‌کند؛ نمی‌تواند Invariantهای اعتبارسنجی پذیرنده را غیرفعال کند. برای شبیه‌سازی همان configuration/conditions و `declaration` شامل `max_amount_minor`, `max_tenure_months`, `currency` را ارسال کنید.

### نمونه انتشار

```json
{"command_id":"7d87b387-b651-4b13-b732-c7ce2e182753","expected_revision":1,"reason":"Approved standard merchant terms"}
```

### نمونه فعال‌سازی

```json
{
  "assignment_id": "771e818e-00ea-486c-a477-51cfd4b4d34c",
  "policy_version_id": "a28e5a84-ab43-4af6-9aa4-e324ad9895ee",
  "priority": 100,
  "valid_from": "2027-01-01T00:00:00Z",
  "reason": "Initial policy activation"
}
```

زمان‌ها نمونه هستند. برای انقضا `command_id`، `valid_until` و `reason` را ارسال کنید. برای فعال‌سازی مجدد Assignment جدید بسازید. تداخل اولویت برابر در بازه مشترک (در یک خانواده و یک Scope/Subject) با Conflict رد می‌شود. تغییر گروهی اولویت با API reorder انجام می‌شود و نسخه قبلی Assignment حفظ می‌شود.

در زمان اجرا، Assignmentهای منطبق از همه Scopeهای قابل اعمال با اولویت نزولی و سپس شناسه Assignment مرتب می‌شوند. اگر دو Policy منطبق در خانواده‌های `first_match` بالاترین اولویت برابر داشته باشند (حتی از دو Scope مختلف)، عملیات به‌جای انتخاب تصادفی متوقف می‌شود؛ پس اولویت‌های معنادار و غیرمتداخل تعریف کنید.

در نبود پالیسی معتبر، عملیات بیزینسی جدید وابسته به آن متوقف می‌شود. APIهای Admin و بازپرداخت تعهدات قبلی باقی می‌مانند.


## تغییر اولویت اتمیک

```json
{
  "command_id":"8cf85803-a792-4633-99cb-fbdbe87e3ae0",
  "family_code":"checkout",
  "scope":"credit_owner",
  "subject_id":"2f6d2f52-6f0c-4c7e-8d0d-0a5d4f0b6a11",
  "reason":"Reorder approved policies",
  "items":[{"assignment_id":"771e818e-00ea-486c-a477-51cfd4b4d34c","replacement_assignment_id":"c8cb5096-f52e-4660-b512-8c8190bb04d1","priority":200}]
}
```

هر درخواست reorder فقط به **یک خانواده و یک Scope/Subject** مربوط است، چون اولویت‌ها فقط داخل همین گروه قابل مقایسه‌اند:

- `family` اجباری است.
- `scope` اختیاری است و پیش‌فرض آن `global` است. باید یکی از `scopes` همان خانواده باشد.
- `subject_id` برای `global` پیش‌فرض `*` است و برای هر Scope دیگر (مالک اعتبار، گروه، پذیرنده) باید صریحاً ارسال شود. برای `global` فقط `*` مجاز است.
- هر `assignment_id` در `items` باید دقیقاً به همان `family`، `scope` و `subject_id` تعلق داشته باشد. در غیر این صورت کل درخواست با خطای Conflict (HTTP 409) رد می‌شود و هیچ تغییری اعمال نمی‌شود. برای چند Scope یا چند خانواده، چند درخواست جدا با `command_id` جدا بفرستید.
- مقدار نامعتبر `scope`/`subject_id` یا خانواده ناشناخته خطای ورودی نامعتبر است.

حداکثر ۱۰۰ مورد؛ تغییر همه یا هیچ‌کدام. در Retry همان command_id، actor و Body را استفاده کنید. نتیجه موفق اولیه برمی‌گردد؛ Body متفاوت Conflict است. برای تغییرات مستقل ID جدید تولید شود.

## شبیه‌سازی و قواعد Checkout

`simulate` برای هر پنج خانواده یک اجرای آزمایشی با **همان Evaluator واقعی** است، نه صرفاً تطبیق شرط. بدنه شامل `configuration`، `conditions` و برای خانواده‌های غیر از Merchant، `facts` با مقادیر فرضی و نوع دقیق اعلام‌شده در `facts` همان خانواده است (Fact ناشناخته، نوع نادرست، یا Fact مورد نیاز شرط که ارسال نشده باشد، خطای ورودی نامعتبر است). برای Merchant به‌جای `facts`، `declaration` فرضی شامل `max_amount_minor`، `max_tenure_months` و `currency` ارسال می‌شود. شبیه‌سازی فقط همان یک configuration فرضی را بررسی می‌کند؛ Assignmentهای موجود، Scope و اولویت را اعمال نمی‌کند و هیچ Decision، نوشتن پایگاه داده یا اثر Financial Core ندارد. نتیجه تأیید خرید یا اعتبار واقعی نیست.

مقدار `mode` در پاسخ:

| خانواده | `mode` |
| --- | --- |
| `merchant_provisioning` | `merchant_evaluation` |
| `checkout` | `checkout_evaluation` |
| `initial_credit_limit` | `initial_credit_limit_evaluation` |
| `collections` | `collections_evaluation` |
| `repayment_reminder` | `repayment_reminder_evaluation` |

`configuration_match` فقط برای خانواده‌ای است که Evaluator اختصاصی ندارد و امروز هیچ خانواده فعلی از آن استفاده نمی‌کند؛ UI نباید فقط به این مقدار وابسته باشد.

شکل پاسخ شبیه‌سازی (نتیجه‌ی مستقل از خانواده):

```json
{
  "family_code": "checkout",
  "mode": "checkout_evaluation",
  "matched": true,
  "approved": false,
  "configuration": {},
  "output": {},
  "examined": [{"reference": "simulation", "matched": true, "reason": "hypothetical conditions matched the supplied facts"}],
  "selected_reason": "hypothetical conditions matched the supplied facts"
}
```

- `matched`: شرط‌های فرضی با Factها منطبق بودند یا نه. اگر `false` باشد، `output` و `configuration` در پاسخ نیست و `examined` یک مورد با `matched: false` دارد.
- `output`: خروجی Evaluator به صورت JSON و مخصوص هر خانواده. Checkout: `credit_kind`، `installment_count`، `decision_ttl_seconds`، `first_installment_payment_window_seconds`، `max_financed_amount_minor`، `financing_mode`، `activation_mode`، `due_date_rule`، `grace_period_days`، `reminder_lead_days`. Initial credit: `default_amount_minor`، `max_amount_minor`، `currency`، `valid_for_seconds`، `approval_reason_code`. Collections: `default_after_days`، `late_fee_rate_numerator`، `business_location`. Reminder: `pre_due_hour`، `due_today_hour`، `grace_hour`. Merchant: همان `terms`.
- `approved`: فقط برای خروجی‌های شبیه تأیید (Merchant و Initial credit) می‌تواند `true` باشد و برای بقیه همیشه `false` است؛ به‌معنی تأیید یک مشتری یا پذیرنده واقعی نیست.
- `issues`: فقط برای Merchant، وقتی declaration فرضی با configuration سازگار نباشد (`selected_reason` توضیح می‌دهد و `approved` برابر `false` است).
- `terms`: فقط برای Merchant و برای سازگاری با نسخه قبلی؛ داده همان `output` است.
- `examined`: فهرست Policyهای فرضی بررسی‌شده؛ در شبیه‌سازی تک‌configuration همیشه حداکثر یک مورد دارد و `reference` آن ثابت `simulation` است، نه شناسه واقعی Policy.

تغییرات نسبت به شکل قبلی پاسخ: فیلدهای `family`، `output`، `examined` و `selected_reason` اضافه شده‌اند، `mode` برای چهار خانواده غیر Merchant دیگر `configuration_match` نیست و `approved` برای Initial credit نیز می‌تواند `true` باشد. فیلدهای `configuration`، `mode`، `matched`، `approved`، `issues` و `terms` حفظ شده‌اند؛ کلاینتی که فقط `terms` Merchant را می‌خواند همچنان کار می‌کند. نوع اعتبار در Checkout علاوه بر شرط مدیر، به صورت اجباری با configuration تطبیق داده می‌شود. کارمزد روزانه Collections بر پایه numerator / 100000 محاسبه می‌شود؛ صفر به معنای عدم کارمزد است.

## رفتار در زمان اجرا (برای راهنمای کاربر)

- نبود Policy معتبر برای یک خانواده، شروع عملیات جدید وابسته به آن (مثلاً صدور تعهد جدید) را متوقف می‌کند؛ هیچ مقدار پیش‌فرض تجاری ساخته نمی‌شود. APIهای Admin Policy Maker همچنان کار می‌کنند.
- بازپرداخت و مدیریت تعهدات قبلی از شناسه Policy و نسخه‌ای که هنگام صدور ثبت شده استفاده می‌کند، نه Assignment فعلی؛ پس انقضا یا تغییر Assignment شرایط تعهدات موجود را تغییر نمی‌دهد.
- در `first_match` اگر بالاترین اولویت میان دو Policy منطبق برابر باشد، عملیات متوقف می‌شود.
- در `deny_overrides` (در صورت استفاده آینده) وجود یک Policy منطبق با اثر Deny بر Allowها غالب است؛ در `collect_matches` همه Policyهای منطبق جمع می‌شوند و اولویت برابر مجاز است.

دلایل ثبت‌شده Decision با `GET /admin/decisions/{decision_id}/reasons` و دسترسی `bnpl:decisions:read:any` قابل مشاهده است. تست‌های سراسری و Benchmark همچنان الزامی هستند. اعداد اندازه‌گیری‌شده عملکرد (و آنچه اندازه‌گیری نشده، از جمله مقیاس ۱ میلیون عضو) فقط در [سند راستی‌آزمایی عملکرد](../architecture/policy-maker-performance.md) آمده است؛ این سند ادعای ظرفیت نمی‌کند. توضیح معماری در [سند معماری Policy Maker](../architecture/policy-maker.md) است.
