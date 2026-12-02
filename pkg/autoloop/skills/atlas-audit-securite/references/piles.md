# Piles : routes, garde et pièges

Une section par pile : où sont les routes, comment le garde s'applique, les pièges que le
framework rend faciles, et des motifs pour lister la surface d'un coup. Ce sont des rappels,
incomplets. Les versions corrigées sont celles connues en 2026 : vérifie celle du projet dans
son manifeste ou son lockfile.

Les motifs sont pour `git grep -nIE`, qui ne lit que les fichiers suivis (ni dépendances, ni
build, ni la copie de cette skill). Hors git, mêmes motifs avec `grep -rnIE` et
`--exclude-dir=` pour `node_modules`, `.git`, `.claude` et `.agents`, ou avec `rg`.

## Node : Express, Fastify, NestJS (motif commun avec Next.js)

```sh
git grep -nIE -e '\b(app|router|api|server|fastify)\.(get|post|put|patch|delete|all|use|route)\(' \
  -e 'export (async )?function (GET|POST|PUT|PATCH|DELETE)\b' -e '@(Get|Post|Put|Patch|Delete|UseGuards|Public)\(' \
  -e 'use server' -e 'matcher' -- '*.js' '*.jsx' '*.ts' '*.tsx' '*.mjs'
```

- Routes : `app.get`, `router.post`…, montées par `app.use('/api', router)`. Fastify : garde en
  `preHandler` ou `onRequest`. NestJS : `@Controller` et `@Get`, garde `@UseGuards` ou global
  par `APP_GUARD`, souvent avec un décorateur `@Public()` maison.
- Garde : `app.use(auth)` ne vaut que pour les routes déclarées après lui, dans l'ordre du
  fichier ; `router.use(auth)` ne vaut que pour ce routeur.
- Pièges :
  - route déclarée avant `app.use(auth)`, ou routeur monté sans le garde ;
  - `@Public()` posé sur une route qui écrit ;
  - `req.body.x` peut être un objet : `{"password": {"$ne": null}}` passé à `findOne` connecte
    sans mot de passe (Mongo) ;
  - `express.json()` global avant la route du webhook : le corps brut est perdu, la signature
    ne peut plus être vérifiée, et le contrôle a souvent été retiré pour « faire marcher » ;
  - `express.static` sur un dossier qui contient des téléversements ou de la config ;
  - `_.merge`, `_.set` ou une copie récursive d'un objet de l'utilisateur : pollution de
    prototype par `__proto__`.
- Puits propres : `child_process.exec` (passe par un shell), `eval`, `new Function`, `vm`,
  `res.sendFile` sans l'option `root`.

## Next.js

- Routes : `app/**/route.ts` (fonctions `GET`, `POST`…), `pages/api/**`, actions serveur
  (`'use server'`), et `middleware.ts` avec `config.matcher`. Motif : celui de la section Node.
- Garde : `middleware.ts` ne couvre que ce que `matcher` désigne. Un contrôle dans un
  `layout.tsx` ou une page ne protège ni les route handlers ni les actions serveur.
- Pièges :
  - chaque action serveur est un POST public : elle vérifie la session elle-même, même si la
    page qui l'appelle est protégée ;
  - `matcher` qui exclut `/api` ou oublie un dossier ;
  - auth posée seulement dans `middleware.ts`, Next.js auto-hébergé avant 12.3.5, 13.5.9,
    14.2.25 ou 15.2.3 : l'en-tête `x-middleware-subrequest` saute le middleware
    (CVE-2025-29927) ;
  - objet de base entier passé à un composant client ou renvoyé par `getServerSideProps` :
    tous ses champs partent au navigateur (hash du mot de passe, jetons) ;
  - clé secrète dans une variable `NEXT_PUBLIC_`.

## Python

```sh
git grep -nIE -e '@\w+\.(route|get|post|put|patch|delete|before_request)\b' -e '\b(re_)?path\(' \
  -e 'login_required|LoginRequiredMixin|permission_classes|DEFAULT_PERMISSION|Depends\(|dependencies=|csrf_exempt' -- '*.py'
```

### Flask

- Routes : `@app.route`, `@bp.route`, `@app.get`. Garde : `@login_required`, `before_request`.
- Pièges :
  - `@login_required` au-dessus de `@app.route` : Flask enregistre la vue nue. Bon ordre :
    `@app.route` d'abord, le garde juste en dessous ;
  - `app.run(debug=True)` dans le fichier lancé en prod : console de débogage exposée ;
  - `render_template_string` avec une entrée : injection de gabarit, souvent exécution de code ;
  - `send_file` avec un chemin de l'utilisateur (`send_from_directory`, lui, borne le chemin) ;
  - `SECRET_KEY` en dur : les cookies de session sont signés avec, donc falsifiables.

### Django et Django REST Framework

- Routes : `urls.py` (`path`, `re_path`, `router.register`). Garde : `@login_required`,
  `LoginRequiredMixin` (tout à gauche des classes parentes), `permission_classes`.
- Pièges :
  - DRF sans `DEFAULT_PERMISSION_CLASSES` dans les réglages : tout est `AllowAny` ;
  - `queryset = Model.objects.all()` sans `get_queryset` filtré par `request.user` : chaque
    compte lit tout ;
  - `ModelSerializer` avec `fields = '__all__'`, ou sans `read_only_fields` pour `owner` et
    `is_staff` : affectation de masse ;
  - `ALLOWED_HOSTS = ['*']` : le lien du mot de passe oublié se bâtit sur l'en-tête `Host`
    choisi par l'attaquant ;
  - `DEBUG = True` ou `SECRET_KEY` commitée dans les réglages lus en prod ;
  - `@csrf_exempt` sur une vue authentifiée par cookie ;
  - `.extra()`, `.raw()`, `RawSQL`, `cursor.execute(f"…")`. Mais `cursor.execute("… %s", [x])`
    est paramétré : ce n'est pas une faille ;
  - `mark_safe`, `|safe`, `{% autoescape off %}`.

### FastAPI

- Routes : `@app.get`, `@router.post`, `include_router`. Garde : `Depends(get_current_user)`
  par route, ou `dependencies=[…]` sur le routeur ou à l'inclusion.
- Pièges :
  - une route du routeur sans la dépendance, alors que ses voisines l'ont ;
  - modèle Pydantic de mise à jour qui accepte `role`, `is_admin` ou `owner_id` ;
  - pas de `response_model` : l'objet renvoyé part avec tous ses champs (`hashed_password`).

### Puits Python communs

`subprocess(…, shell=True)`, `os.system`, `eval`, `pickle.loads`, `yaml.load` sans
`SafeLoader`, `tarfile.extractall` sans `filter="data"` (le défaut depuis Python 3.14),
`os.path.join(base, entrée)` (une entrée absolue repart de la racine), `requests.get` sur une
URL de l'utilisateur, `random` pour un jeton (il faut `secrets`).

## Go : net/http, chi, gin, echo

```sh
git grep -nIE -e '\.(HandleFunc|Handle|Get|Post|Put|Patch|Delete|GET|POST|PUT|PATCH|DELETE|Any)\("([A-Z]+ +)?/' \
  -e '\.(Group|Route|Mount|Use|With)\(' -- '*.go' ':!*_test.go'
```

- Routes : `mux.HandleFunc("GET /x", h)`, chi `r.Get`, `r.Route`, `r.Group`, `r.With(mw).Get`,
  `r.Mount` ; gin `r.GET`, `r.Group("/api", mw)` ; echo `e.GET`, `e.Group("/admin", mw)`.
- Garde : chi applique `r.Use` aux routes de ce routeur et de ses sous-routeurs (et refuse un
  `Use` après une route) : la faille est une route posée sur le routeur parent, hors du `Group`
  ou du `Route` protégé. Gin : un `Use` ne vaut que pour les routes déclarées après lui.
  net/http seul : chaque handler est enveloppé à la main ; la faille est celui qui ne l'est pas.
- Pièges :
  - `import _ "net/http/pprof"` et `http.DefaultServeMux` servi en public : `/debug/pprof`
    est ouvert ;
  - gorilla/websocket avec `CheckOrigin` qui rend `true` et une auth par cookie : n'importe
    quel site ouvre la socket au nom de l'utilisateur (sans `CheckOrigin`, le défaut est sûr) ;
  - `text/template` pour du HTML, ou `template.HTML(entrée)` ;
  - `filepath.Join(root, entrée)` nettoie `..` et sort du dossier. Sûrs :
    `filepath.Join(root, filepath.Clean("/"+p))`, `filepath.IsLocal`, `os.Root` (Go 1.24).
    `http.ServeFile` refuse `..` dans l'URL, pas dans le nom que tu lui passes ;
  - `exec.Command("sh", "-c", …)` ; `exec.Command("git", entrée)` sans `--` : option injectée ;
  - `fmt.Sprintf` pour du SQL ; `==` sur un jeton ; `math/rand` pour un jeton ;
  - golang-jwt : `Parse` dont la keyfunc ne vérifie pas `token.Method` ;
  - `json.NewDecoder(r.Body).Decode(&user)` puis enregistrement : le client fixe `Role` ou
    `OwnerID`.

## PHP : Laravel

```sh
git grep -nIE -e 'Route::|middleware|->group|withoutMiddleware' -- 'routes/'
git grep -nIE -e '->all\(\)|\$guarded *= *\[\]|\$fillable|authorize\(|Gate::|whereRaw|DB::raw|\{!!' -- 'app/' 'resources/'
```

- Routes : `routes/web.php`, `routes/api.php`, `Route::resource`. Garde :
  `Route::middleware('auth')->group(…)`, ou `$this->middleware('auth')->except([…])`.
- Pièges :
  - route hors du groupe, ou `except` trop large ;
  - liaison de modèle (`{post}` → `Post $post`) sans `$this->authorize()`, policy ni `->can()` :
    chaque compte charge l'objet de tous ;
  - `Model::create($request->all())` ou `->update($request->all())` avec `$guarded = []`, ou
    `is_admin` dans `$fillable` ;
  - `whereRaw("… $x")`, `selectRaw`, `orderByRaw`, `DB::raw` avec une entrée ;
  - `{!! $x !!}` dans Blade ;
  - `.env` commité avec `APP_KEY` ou `APP_DEBUG=true` : la clé déchiffre et forge les cookies ;
  - `VerifyCsrfToken::$except` trop large.
- PHP en général : `==` sur un hachage ou un jeton (`"0e12" == "0e99"` est vrai, il faut
  `hash_equals`) ; `include` ou `file_get_contents` sur un chemin de l'utilisateur ; `rand`,
  `mt_rand`, `uniqid` pour un jeton (il faut `random_bytes`).

## Ruby : Rails

```sh
git grep -nIE -e 'before_action|skip_before_action|skip_forgery|protect_from_forgery|authorize|policy_scope|verify_authorized' -- 'app/controllers/'
git grep -nIE -e '\.find\(params|permit!|html_safe|raw\(|where\("[^"]*#\{|redirect_to params|send_file params' -- 'app/'
```

- Routes : `config/routes.rb` (`resources`). Garde : `before_action :authenticate_user!`,
  `skip_before_action`, `only:`, `except:` ; Pundit `authorize` et `policy_scope`.
- Pièges :
  - `Model.find(params[:id])` au lieu de `current_user.models.find(params[:id])` ;
  - Pundit sans `after_action :verify_authorized` : une action oubliée passe sans contrôle ;
  - `params.permit!`, ou `permit(:role)` ;
  - `where("name = '#{params[:q]}'")`. Sûrs : `where(name: x)`, `where("name = ?", x)`.
    `order(params[:sort])` est refusé par Rails ≥ 6.1, sauf avec `Arel.sql` ;
  - `raw`, `.html_safe`, `<%==` ;
  - `redirect_to params[:url]` : bloqué par Rails ≥ 7 (`raise_on_open_redirects`), sauf
    `allow_other_host: true` ou `load_defaults` ancien ;
  - `skip_forgery_protection`, ou `protect_from_forgery with: :null_session`, sur des
    contrôleurs à cookie ;
  - `send_file params[:path]`, `Marshal.load`, `YAML.unsafe_load` ; `secret_key_base` commitée.

## Supabase et Firebase (le navigateur lit la base)

```sh
git grep -niE -e 'create table|row level security|create policy|using \(true\)|security definer' -- '*.sql'
git grep -nIE -e 'allow (read|write)|\.(read|write)"' -- '*.rules' '*rules.json'
git grep -nIE -e 'service_role|SERVICE_ROLE' -- ':!*.md'
```

- Supabase : la clé anon est publique, donc chaque table du schéma exposé (`public`) a besoin
  de la RLS et de policies sur `auth.uid()`. Une table créée en SQL n'a pas la RLS par défaut :
  les `create table` des migrations sans `enable row level security` en face sont ouvertes.
  - policy `using (true)` ou `with check (true)` sur une écriture ;
  - clé `service_role` dans le code client ou une variable `NEXT_PUBLIC_` ou `VITE_` : elle
    passe outre toute RLS, c'est un 5 ;
  - bucket de stockage public pour des fichiers privés ; fonction `security definer`
    appelable sans contrôle.
- Firebase : `firestore.rules`, `storage.rules`, `database.rules.json`.
  - `allow read, write: if true;`, ou règle du mode test bornée par une date ;
  - `if request.auth != null` : tout compte lit les données de tous ;
  - l'`apiKey` du client est publique par conception : ce n'est pas une fuite.

## Puits, toutes piles

Un puits ne compte que si une requête le nourrit : ces motifs donnent des candidats, pas des
pistes.

```sh
git grep -nIE -e 'child_process|execSync|execFile|shell=True|os\.system|os\.popen|exec\.Command\(|shell_exec|passthru|proc_open' \
  -e 'RawUnsafe|whereRaw|orderByRaw|DB::raw|\.raw\(|\.extra\(|RawSQL|\bf.(SELECT|INSERT|UPDATE|DELETE)\b' \
  -e '(SELECT|INSERT|UPDATE|DELETE|WHERE)[^;]*(\$\{|\+ *[a-zA-Z_])|Sprintf\("(SELECT|INSERT|UPDATE|DELETE)' \
  -e 'pickle\.loads?\(|yaml\.load\(|unserialize\(|Marshal\.load|render_template_string' -- ':!*test*' ':!*spec*' ':!*.md'
git grep -nIE -e 'dangerouslySetInnerHTML|v-html|\.innerHTML *=|\| *safe\b|mark_safe|\{!! *\$|html_safe|template\.HTML\(' \
  -e 'sendFile|send_file|ServeFile|redirect(_to)?\(.*(req\.|params|query|next|return)' \
  -e '\b(fetch|axios\.(get|post)|requests\.(get|post)|httpx\.(get|post)|urlopen|http\.Get)\([^)]*(url|uri|href|link)' -- ':!*test*' ':!*spec*' ':!*.md'
```
