# اصلاحات بازبینی مستقل فاز ۱

**شاخه:** `feat/person-shared-credit-v1-20261124` (نوک شاخه، نه `ec9e0f9`)  
**تاریخ:** ۲۰۲۶-۱۲-۰۸  
**نسخه انگلیسی:** [`phase-1-independent-review.md`](phase-1-independent-review.md)  
**محدوده:** فقط P1-01 تا P1-07. بازبینی فاز ۲ شروع نشده است.

## خلاصه

هر هفت Finding روی سورس فعلی **معتبر** تشخیص داده شد و روی نوک شاخه برطرف شد.
Dual-read / Backfill / سازگاری قدیمی انجام نشده است.

تصمیم محصول نهایی است: برای `checkout` و `customer_financing_fee`، ترتیب `credit_owner → credit_group → merchant_profile → global` اعمال می‌شود. اولویت فقط در یک Scope و برای یک Subject مقایسه می‌شود.

---

## P1-01 — تقدم Scope و حل Priority

| | |
| --- | --- |
| **معتبر؟** | **بله** |
| **علت ریشه** | ادغام همه Scopeها و مقایسه Priority بین Scope؛ در حالی که Activation فقط داخل یک Partition تعارض را می‌سنجید. |
| **راه‌حل** | `Family.ScopePrecedence` تحت کنترل کد. `Snapshot.Select` بر اساس تقدم Scope قدم می‌زند؛ Priority فقط داخل Scope. ترتیب Caller بی‌اثر است. Deny از Scope پایین‌تر در `deny_overrides` حفظ می‌شود. |
| **فایل‌ها** | `dynamicpolicy/registry.go`, `resolver.go`, تعاریف Family، `policy-maker.md` |
| **تست‌ها** | تقدم Scope در first_match، Deny از Scope پایین‌تر، تعارض داخل Scope |

## P1-02 — نسخه‌بندی Evaluator تاریخی

| | |
| --- | --- |
| **معتبر؟** | **بله** |
| **علت ریشه** | Registry فقط یک تعریف جاری برای هر Family داشت؛ Historical با نسخه جاری مقایسه می‌شد. |
| **راه‌حل** | `EvaluatorKey` + `NewRegistryWithHistorical`. `Family()` فقط نسخه جاری (فعال‌سازی Evaluator منسوخ ممکن نیست). Historical دقیقاً Evaluator متناظر را اجرا می‌کند؛ Fallback مخفی وجود ندارد. |
| **تست‌ها** | `TestRegistry_HistoricalEvaluatorKeepsV1WhileCurrentIsV2` |

## P1-03 — Composition کامل Runtime

| | |
| --- | --- |
| **معتبر؟** | **بله** |
| **علت ریشه** | Snapshot هر سه استراتژی را داشت؛ Runtime فقط یک Candidate برمی‌گرداند. |
| **راه‌حل** | `Runtime.Select` انتهابه‌انتها؛ `Resolve` برای مسیر تک‌Candidate. اعتبارسنجی تعارض برای `collect_matches` متناسب شد. Composition همچنان متعلق به توسعه‌دهنده Family است. |
| **یادداشت** | هنوز هیچ Family ثبت‌شده‌ای `collect_matches` / `deny_overrides` ندارد؛ رفتار Familyهای موجود تغییر نکرد. |

## P1-04 — شبیه‌سازی واقعی Policy

| | |
| --- | --- |
| **معتبر؟** | **بله** |
| **علت ریشه** | Simulation عملاً Validation تک‌پیکربندی بود. |
| **راه‌حل** | `Simulate` = Validation. `SimulateRuntime` + HTTP `simulate-runtime` = ارزیابی واقعی با Resolver/Evaluator تولید روی Candidateهای پایدار + Draft فرضی، بدون نوشتن Decision/Assignment/FC/Cache. |

## P1-05 — ظرفیت Candidate

| | |
| --- | --- |
| **معتبر؟** | **بله** |
| **علت ریشه** | Runtime سقف ۱۰۰۰ داشت؛ Activation نداشت. |
| **راه‌حل** | ثابت مشترک `MaxCandidatesPerPartition`؛ شمارش هم‌پوشان زیر Family Fence در Activate؛ Fail Closed در Runtime؛ بدون Truncation خاموش؛ عدد ۱۰۰۰ افزایش داده نشد. |

## P1-06 — Invariantهای پایگاه‌داده

| | |
| --- | --- |
| **معتبر؟** | **بله** |
| **علت ریشه** | هویت denormalized Assignment کاملاً مقید نبود؛ guard درج با BEFORE INSERT ردیف‌های CTE هم‌عبارت را نمی‌دید. |
| **راه‌حل** | `guard_policy_assignment_update` (BEFORE UPDATE)، `guard_policy_assignment_insert` (CONSTRAINT TRIGGER AFTER INSERT DEFERRABLE INITIALLY DEFERRED)، `guard_policy_family_revision_update`. ثبت در `invariants` و GRANT EXECUTE. ستون‌های denormalized برای شکل کوئری تاریخی نگه داشته شدند. |
| **جداول** | `policy_assignments`, `policy_family_revisions`, `policy_versions` |

## P1-07 — شواهد Decision

| | |
| --- | --- |
| **معتبر؟** | **بله** |
| **علت ریشه** | فقط Policy ID/Version ثبت می‌شد، نه provenance انتخاب. |
| **راه‌حل** | مسیرهای واقعی خرید، تخصیص ثابت اعتبار و ورود/خروج از وضعیت نکول، شواهد همان Assignment ارزیابی‌شده را ثبت می‌کنند. شواهد خرید کارمزد هر قسط (حتی صفر صریح) و Assignment وصول تثبیت‌شده را نگه می‌دارد. مسیر تاریخی شواهد ثبت‌شدهٔ تصمیم اولیه را می‌خواند، نه Policy جاری. `RuleVersion` نسخهٔ Evaluator واقعی است، نه نسخهٔ Configuration. Helper قدیمی که Candidate ناقص می‌ساخت حذف شد. |
| **راستی‌آزمایی** | تست مسیر واقعی خرید، شناسهٔ Assignment ثبت‌شده را در تأیید و رد بررسی می‌کند. تست PostgreSQL حفظ Assignment تاریخی پس از جایگزینی و Rollback هم‌زمان Decision و شواهد را تأیید می‌کند. |

---

## تصمیم‌های معماری

1. تقدم Scope متعلق به توسعه‌دهنده Family است، نه Admin.
2. Priority بین Scopeها مقایسه نمی‌شود.
3. Evaluator تاریخی در Registry است؛ Admin نمی‌تواند Evaluator منسوخ را برای خرید جدید فعال کند.
4. ظرفیت یک ثابت مشترک در نوشتن و خواندن است.
5. Simulation Runtime فقط خواندنی از Selector تولید است.
6. بررسی هویت درج Assignment تا commit به تعویق می‌افتد تا CTE هم‌تراکنش معتبر بماند.
7. تقدم نهایی checkout/fee: `credit_owner → credit_group → merchant_profile → global`.

## عملکرد (میکروبنچ این میزبان)

| مورد | p99 تقریبی |
| --- | --- |
| first_match، ۱۰ Candidate | ~۲۲ µs |
| first_match، ۱۰۰۰ | ~۱٫۱ ms |
| collect_matches، ۱۰۰۰ | ~۳٫۱ ms |

هدف p99 زیر ۵ ms برای Evaluator درون‌حافظه برای first_match در ظرفیت Partition برآورده شد. Soak یک‌میلیون عضو / ۱۰k–۳۰k rpm در این گذر تکرار نشد.

## Verification

| بررسی | نتیجه |
| --- | --- |
| `gofmt` | انجام شد |
| `make build-development` | **PASS** |
| `make build-production` | **PASS** |
| `make test-all` | **PASS** — ۳۴۵۰ تست، ۴ skip (Gotenberg)؛ Postgres یکپارچه اجرا شد |
| Race روی `dynamicpolicy` و `policymanagementuc` | **PASS** |
| IT متمرکز privilege / migrator / LoadProfile | **PASS** |
| `graphify update .` | اجرا شد |

## باقی‌مانده غیرمسدودکننده

1. تأیید ترتیب `merchant_profile` در برابر `credit_group` برای checkout و fee.
2. Soak اختیاری ظرفیت و بار Policy Maker.
3. تا تأیید مجدد این گذر، وارد بازبینی مستقل فاز ۲ نشوید.

طبق دستور: Commit / Push انجام نشده است.
