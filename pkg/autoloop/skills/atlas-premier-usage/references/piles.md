# Où vit chaque étape, selon la pile

Une section par pile : où se trouve chaque étape du parcours, puis les pièges propres à la pile quand il y en a. « Hors dépôt » : ça se règle chez un service ou un hébergeur. Les versions bougent (faits notés en 2026) : vérifie celle du projet.

## React (Vite, CRA) avec React Router

- Routes : `createBrowserRouter([...])` ou `<Routes><Route path=…>` dans `main.tsx`, `App.tsx`, `router.tsx`. TanStack Router : `src/routes/` (`__root.tsx`).
- Gardes : `ProtectedRoute`, `RequireAuth`, `<Navigate to="/login">`, un `loader` qui appelle `redirect()`.
- Après inscription : `navigate('/…')` dans le `onSubmit` ou le `onSuccess` du formulaire.
- Compte créé : côté API. Si l'API est dans un autre dépôt, ce qu'elle crée est hors dépôt.
- Vide : un `.map(` sans test de longueur. Les tableaux ont leur propre état vide : `locale.emptyText` (antd), `slots.noRowsOverlay` (MUI DataGrid), `noDataComponent`.
- Messages : `toast(` (react-hot-toast, sonner, react-toastify), `enqueueSnackbar` (notistack), `useToast` (Chakra 2) ou `toaster.create` (Chakra 3), `notifications.show` (Mantine), `message.success` (antd). Piège : le conteneur (`<Toaster />`, `<ToastContainer />`, `<Notifications />`) doit être monté au-dessus de la page, sinon rien ne s'affiche.
- Liste après création : TanStack Query `invalidateQueries`, ou un `onSuccess` global dans `new QueryClient({ mutationCache: new MutationCache({ onSuccess }) })`.
- Saisie : `reset(` (react-hook-form), `resetForm` (Formik), `e.target.reset()`. Appelés avant la fin de la requête ou dans un `finally`, ils effacent la saisie même en cas d'échec.
- Langue : `<html lang>` dans `index.html` ; react-i18next (`lng`, `fallbackLng`, `public/locales/<langue>/*.json` ou `src/locales`) ; react-intl (`defaultLocale`). zod et yup ont des messages par défaut en anglais, sauf message donné ou langue réglée (`z.setErrorMap` en zod 3, `z.config(z.locales.<langue>())` en zod 4, `setLocale` pour yup).

## Next.js

- Routes : App Router `app/**/page.tsx`. Les dossiers entre parenthèses `(auth)` n'apparaissent pas dans l'URL. Pages Router : `pages/**`.
- Gardes : `middleware.ts` (à la racine ou dans `src/`), renommé `proxy.ts` depuis Next.js 16, et son `matcher` ; `redirect()` dans un composant serveur ; `getServerSideProps` qui rend `redirect`.
- Après inscription : `redirect('/…')` dans une Server Action, `router.push`. NextAuth / Auth.js : `pages.newUser` (premier passage) et `callbackUrl`. Clerk : `signUpFallbackRedirectUrl`, `signUpForceRedirectUrl` (en props ou en variables `*_CLERK_SIGN_UP_*` dans `.env*`), l'ancien `afterSignUpUrl`.
- Chargement : `loading.tsx` dans le dossier de la route ou au-dessus.
- Liste après création : `revalidatePath`, `revalidateTag` ou `router.refresh()`. Sans eux, après une Server Action, la liste ne bouge pas.
- Langue : next-intl (`messages/<langue>.json`, `defaultLocale` dans `i18n/routing.ts`), next-i18next (`next-i18next.config.js`).
- Le reste comme React.

## Vue et Nuxt

- Routes : `routes: [` dans `src/router/index.(js|ts)`. Nuxt : `pages/**.vue`.
- Gardes : `router.beforeEach`, `meta: { requiresAuth }`. Nuxt : `middleware/*.ts`, `definePageMeta({ middleware })`.
- Après inscription : `router.push`. Nuxt : `navigateTo(`.
- Vide : `v-if="!items.length"` ou `v-else` à côté du `v-for`.
- Messages : `useToast` (vue-toastification, PrimeVue), `ElMessage` (Element Plus), `$q.notify` (Quasar), `v-snackbar` (Vuetify).
- Langue : vue-i18n `createI18n({ locale, fallbackLocale, messages })`, `src/locales`. Nuxt : `defaultLocale` de `@nuxtjs/i18n` dans `nuxt.config`, dossier `locales/` ou `i18n/locales/`.

## SvelteKit

- Routes : `src/routes/**/+page.svelte`, `+page.server.ts` (`load`, `actions`), `+layout.svelte`.
- Gardes : `handle` dans `src/hooks.server.ts`, `redirect(303, …)` dans un `load`.
- Après inscription : `redirect(303, '/…')` dans l'action du formulaire.
- Vide : `{#each items as item}…{:else}…{/each}`.
- Saisie : l'action rend `fail(400, { email, … })` et la page relit `form?.email`. Sans cela, une erreur vide le formulaire.
- Langue : `<html lang>` dans `src/app.html`, paraglide (`messages/<langue>.json`), svelte-i18n.

## Angular

- Routes : `app.routes.ts` ou `RouterModule.forRoot(`. Gardes : `canActivate`, `CanActivateFn`. Après : `router.navigate(`, `navigateByUrl(`.
- Vide : `@for (…) { } @empty { }`, `*ngIf="!items.length"`.
- Langue : ngx-translate (`assets/i18n/*.json`, `setDefaultLang`), i18n natif (`messages.<langue>.xlf`, `sourceLocale` dans `angular.json`).

## Express (EJS, Pug, Handlebars)

- Routes : `app.get('/', …)`, `router.post('/signup', …)`, dossier `routes/`.
- Gardes : middlewares `ensureAuthenticated`, `isLoggedIn`, `requireAuth` ; passport `successRedirect`, `failureRedirect`.
- Après inscription : `res.redirect('/…')` dans le handler POST. Compte créé : ce même handler (`User.create`, `INSERT INTO users`).
- Vide : EJS `<% if (items.length === 0) { %>` ; Pug `each item in items` puis `else` ; Handlebars `{{#each}}…{{else}}…{{/each}}`.
- Messages : connect-flash `req.flash('info', …)`. Piège : il ne s'affiche que si un middleware le passe aux vues (`res.locals.messages = req.flash()`) et que le gabarit lit la même clé. Lire `req.flash()` le vide : le premier qui le lit le prend.
- Saisie : `res.render('signup', { email, errors })` et `value="<%= email %>"`. Sans eux, une erreur efface tout.
- Validation : express-validator `body('password').isLength({ min: 8 })`, Joi, zod.
- Langue : i18n ou i18next (`locales/*.json`, `defaultLocale`).

## Django (avec ou sans allauth)

- Routes : `urls.py` (`path('', …)`, `include(…)`). Gardes : `@login_required`, `LoginRequiredMixin`, `LOGIN_URL`.
- Après inscription : `redirect(…)` dans la vue d'inscription, `LOGIN_REDIRECT_URL`. allauth : `ACCOUNT_SIGNUP_REDIRECT_URL`, `get_signup_redirect_url` d'un adapter.
- Compte créé : la vue ou le `save()` du formulaire, les signaux `post_save` sur User, le signal allauth `user_signed_up`.
- Champs : `fields = [...]` dans `forms.py` ; allauth `ACCOUNT_SIGNUP_FIELDS` (ou les anciens `ACCOUNT_*_REQUIRED`) ; `AUTH_PASSWORD_VALIDATORS` dans les réglages.
- Vérification : allauth `ACCOUNT_EMAIL_VERIFICATION = "mandatory" | "optional" | "none"`.
- Vide : `{% for %}…{% empty %}…{% endfor %}`.
- Messages : `messages.success(request, …)`. Ils ne s'affichent que si le gabarit de base boucle sur `{% for message in messages %}`.
- Saisie : la vue rend le formulaire lié (`form = SignupForm(request.POST)`). Un formulaire neuf en cas d'erreur efface tout.
- Langue : `LANGUAGE_CODE`, `LocaleMiddleware`, `locale/<langue>/LC_MESSAGES/django.po`, `{% translate %}`, `gettext`. Les messages de Django lui-même suivent `LANGUAGE_CODE`.

## Flask

- Routes : `@app.route`, `@bp.route`. Gardes : `@login_required`, `login_manager.login_view`. Après : `redirect(url_for(…))` dans la vue POST.
- Champs : Flask-WTF `class SignupForm(FlaskForm)`, `validators=[DataRequired(), Length(min=8)]`.
- Vide : Jinja `{% for %}…{% else %}…{% endfor %}`.
- Messages : `flash(msg, catégorie)`. Ils ne s'affichent que si le gabarit appelle `get_flashed_messages()`.
- Langue : Flask-Babel (`BABEL_DEFAULT_LOCALE`, `translations/<langue>/LC_MESSAGES/messages.po`). Les messages par défaut de WTForms sont en anglais.

## Rails (avec Devise)

- Routes : `config/routes.rb` (`root`, `resources`, `devise_for`). Gardes : `before_action :authenticate_user!`.
- Après inscription : `after_sign_up_path_for` dans un RegistrationsController surchargé ; `after_inactive_sign_up_path_for` pour un compte pas encore confirmé ; `after_sign_in_path_for` dans ApplicationController. Sans surcharge : `root_path`.
- Compte créé : `RegistrationsController#create`, callbacks `after_create` / `after_create_commit` du modèle User.
- Champs : vue `app/views/devise/registrations/new.html.erb`, `configure_permitted_parameters` ou `permit(…)`, `validates` du modèle, `config.password_length` dans `config/initializers/devise.rb`.
- Vérification : module `:confirmable` du modèle, `config.allow_unconfirmed_access_for`.
- Vide : `<% if @items.any? %>`, `.empty?`, `.none?`, `render(@items) || …`.
- Messages : `redirect_to …, notice: "…"`, `flash[:x]`. Le layout ne lit souvent que `notice` et `alert`. Piège : `flash.now` suivi d'un `redirect_to` est perdu.
- Saisie : `render :new, status: :unprocessable_entity` (ou `:unprocessable_content`, un 422) garde l'objet. Piège Turbo (Rails 7 et plus) : sans statut d'erreur, la réponse est ignorée et le bouton semble ne rien faire. Un `redirect_to` après une erreur efface tout.
- Langue : `config.i18n.default_locale`, `config/locales/*.yml`. Sans la gem `rails-i18n` ou un fichier de langue complet, les erreurs de validation restent en anglais (« can't be blank ») ; Devise a besoin de `devise.<langue>.yml`.

## Laravel (Breeze, Jetstream, Fortify)

- Routes : `routes/web.php`, `routes/auth.php` (Breeze). Gardes : middlewares `auth`, `verified`, `guest`.
- Après inscription : `RegisteredUserController@store` (`redirect(route('dashboard', …))`, ou `RouteServiceProvider::HOME` dans les versions anciennes). Fortify : `'home'` dans `config/fortify.php`.
- Compte créé : `store`, ou `app/Actions/Fortify/CreateNewUser.php` ; l'événement `Registered` ; les observers du modèle.
- Champs : `$request->validate([...])`, `Rules\Password::defaults()` (réglé dans `AppServiceProvider` par `Password::defaults(…)`).
- Vérification : `implements MustVerifyEmail` sur `User`, middleware `verified`, vue `auth/verify-email` (son bouton de renvoi).
- Vide : `@forelse … @empty … @endforelse`, `@if($items->isEmpty())`.
- Messages : `->with('status', …)` ou `session()->flash`. Ils ne s'affichent que si la vue lit la même clé (`session('status')`).
- Saisie : `old('email')` dans chaque champ ; sans lui, une erreur efface la saisie.
- Langue : `'locale'` dans `config/app.php` (ou `APP_LOCALE`), `lang/<langue>/*.php`, `lang/<langue>.json`. Sans `lang/<langue>/validation.php`, les erreurs de validation sortent en anglais.

## Go (net/http, chi, gin, echo)

- Routes : `http.HandleFunc`, `mux.Handle`, chi `r.Get` / `r.Route`, gin `r.GET`, echo `e.GET`. Gardes : middlewares autour d'un groupe de routes.
- Après : `http.Redirect(w, r, "/…", http.StatusSeeOther)`, `c.Redirect(`.
- Vide : `{{range .Items}}…{{else}}…{{end}}` (html/template), `if len(items) == 0` (templ).
- Messages : souvent un cookie ou une session faits à la main, posés à un endroit et lus à un autre.
- Langue : go-i18n (`active.<langue>.toml`), fichiers JSON intégrés par `embed`.

## Services d'authentification

- Clerk : composant `<SignUp>`. Les champs et la vérification se règlent dans le tableau de bord Clerk : hors dépôt. La redirection est dans le dépôt (voir Next.js).
- Auth0 : écrans hébergés (Universal Login), hors dépôt. `redirect_uri` et `returnTo` sont dans le code.
- Supabase : `supabase.auth.signUp({ …, options: { emailRedirectTo } })`. La confirmation d'email se règle dans le tableau de bord (hors dépôt), ou dans `supabase/config.toml` en local. `error.message` est en anglais.
- Firebase : `createUserWithEmailAndPassword` ; `sendEmailVerification` est appelé ou ne l'est pas. Les erreurs sont des codes `auth/…` (`auth/email-already-in-use`) à traduire, et le message par défaut est en anglais.
- NextAuth / Auth.js : `pages: { signIn, newUser }`, `callbacks.redirect`.
