# Failles : à quoi elles ressemblent, ce qui tient

Une section par classe : la faille, ce qui n'en est pas une, le correctif qui tient, les
correctifs naïfs qui ne tiennent pas (à refuser en relecture), et le test qui prouve que
l'attaque échoue. Ce sont des rappels : une classe absente d'ici, ou une variante qu'ils ne
citent pas, compte autant.

## Route sans garde, rôle

- Faille : route déclarée avant le middleware d'auth, hors du groupe protégé, exclue du
  `matcher`, d'un `except` ou d'un `skip_before_action` ; décorateur d'auth au-dessus de
  `@app.route` (Flask enregistre la vue nue) ; action serveur Next.js (`'use server'`) sans
  contrôle de session ; rôle admin vérifié dans l'interface seulement.
- Pas une faille : garde global posé avant toutes les routes ; rôle vérifié côté serveur ;
  route publique par nature.
- Tient : mettre la route dans le groupe protégé, ou lui poser le garde du projet. Rôle :
  middleware ou policy admin côté serveur, sur le groupe entier. Si le projet a plusieurs
  oublis du même genre, un garde global avec une liste explicite de routes publiques fermerait
  la classe : à proposer dans `notes` plutôt que de tout refaire.
- Ne tient pas : bouton caché ; redirection côté client ; contrôle dans la page mais pas dans
  l'action serveur ou l'API.
- Test : sans session → 401 ; compte simple sur une route admin → 403 ; bon compte → 200.

## Objet d'un autre (IDOR), cloisonnement

- Faille : `find(id)` ou `WHERE id = ?` avec un id venu de la requête, sans propriétaire ni
  organisation ; route imbriquée qui vérifie l'organisation mais pas que l'objet lui
  appartient.
- Pas une faille : filtre dans la requête (`owner_id`, `org_id`, `current_user.things.find`),
  policy appelée, RLS active. Un UUID n'est pas un garde : il retire seulement un point
  d'importance s'il ne fuit nulle part.
- Tient : borner la requête elle-même (`where: { id, userId: session.userId }`,
  `current_user.projects.find(id)`, `Project.objects.filter(owner=request.user).get(pk=pk)`).
  Route imbriquée : vérifier aussi que l'enfant appartient au parent. Répondre 404, comme si
  l'objet n'existait pas.
- Ne tient pas : charger, agir (écriture, email), puis comparer ; filtre sur la liste mais pas
  sur le détail, ou sur GET mais pas sur PUT et DELETE ; propriétaire lu dans le corps.
- Test : comptes A et B ; B demande l'objet de A sur chaque méthode corrigée → 404, et rien n'a
  changé en base ; A demande le sien → 200.

## Affectation de masse

- Faille : corps passé tel quel à l'ORM (`update(req.body)`, `Object.assign`,
  `create($request->all())`, `permit!`, `fields = '__all__'`, struct Go décodée qui a `Role`) :
  le client fixe `role`, `is_admin`, `owner_id`, `plan`.
- Pas une faille : liste blanche de champs, DTO dédié, propriétaire pris dans la session.
- Tient : liste blanche des champs modifiables (`pick`, DTO, `$fillable` sans champ sensible,
  `permit(:name, :bio)`, `read_only_fields`) ; propriétaire et rôle fixés par le serveur.
- Ne tient pas : retirer `role` du corps (liste noire) : le champ suivant (`is_admin`, `plan`,
  `credits`) passera.
- Test : PATCH du profil avec `{"name": "x", "role": "admin"}` → le nom change, le rôle non.

## Secrets : repli, en dur, côté navigateur

- Faille : secret de repli (`JWT_SECRET || 'secret'`, `getenv('KEY', 'dev')`, `SECRET_KEY`
  commitée et lue en prod) : n'importe qui signe une session admin. Clé privée en dur ; clé
  secrète dans une variable `NEXT_PUBLIC_`, `VITE_` ou `REACT_APP_`, donc dans le JavaScript
  servi.
- Pas une faille : le démarrage échoue sans la variable ; la valeur ne sert qu'aux tests ; clé
  publique par conception (`pk_`, clé anon Supabase, `apiKey` Firebase), le risque est alors
  dans les règles d'accès ; valeur factice de `.env.example`.
- Tient : lire la variable et refuser de démarrer si elle manque hors des tests ; la valeur de
  test vit dans la mise en place des tests. Clé en dur : la lire dans une variable, la
  documenter dans `.env.example` sans valeur. Clé dans une variable publique : déplacer l'appel
  côté serveur.
- Ne tient pas : une autre valeur en dur ; un encodage base64 ; la clé déplacée dans un autre
  fichier suivi.
- Test : charger la config sans la variable → erreur claire. Aucune vraie valeur dans le test.

## Jetons et mot de passe oublié

- Faille : `jwt.decode` sans vérification, algorithme non fixé ; jeton de reset ou
  d'invitation tiré de `Math.random`, `random`, `math/rand`, `uniqid` ou de l'heure, sans
  expiration, réutilisable, renvoyé dans la réponse, ou lien bâti sur l'en-tête `Host`.
- Pas une faille : `jwt.verify` avec algorithmes fixés ; générateur cryptographique ; URL de
  base lue dans la config.
- Tient :
  - JWT : `verify`, jamais `decode`, avec la liste des algorithmes fixée et l'expiration
    vérifiée. golang-jwt : `jwt.WithValidMethods`.
  - Jeton de reset ou d'invitation : 32 octets aléatoires (`crypto.randomBytes`,
    `secrets.token_urlsafe`, `crypto/rand`, `random_bytes`, `SecureRandom`), stocké haché,
    valable 15 à 60 minutes, à usage unique, annulé au changement de mot de passe ; lien bâti
    sur l'URL publique de la config ; même réponse que l'email existe ou non.
  - Comparaison : `crypto.timingSafeEqual` (longueurs égales d'abord), `hmac.compare_digest`,
    `subtle.ConstantTimeCompare`, `hash_equals`, `secure_compare`.
- Ne tient pas : jeton plus long mais toujours tiré de `Math.random` ; expiration vérifiée
  dans l'interface seulement.
- Test : jeton utilisé deux fois → second refus ; jeton expiré → refus ; demande avec
  `Host: evil.example` → le lien envoyé garde le domaine de la config.

## Mots de passe, sessions, cookies

- Faille : mot de passe en clair, en MD5 ou SHA ; code OTP ou de reset sans limite d'essais ;
  session gardée après déconnexion ou changement de mot de passe.
- Pas une faille : bcrypt, argon2, scrypt ; SHA pour autre chose qu'un mot de passe.
- Tient :
  - Hachage : argon2id, bcrypt ou scrypt. Pour migrer d'anciens hachages, vérifier à la
    connexion avec l'ancien algorithme puis réécrire avec le nouveau, sans forcer de reset.
    Bcrypt coupe à 72 octets.
  - Limite d'essais sur la connexion, l'OTP et le code de reset, par compte et par IP.
  - Session : nouvel identifiant à la connexion ; session détruite côté serveur à la
    déconnexion et au changement de mot de passe. Cookie : `HttpOnly`, `Secure`,
    `SameSite=Lax`.
- Test : le hachage stocké n'est pas le mot de passe et se vérifie avec la librairie ; un ancien
  compte se connecte encore et son hachage est réécrit ; `Set-Cookie` porte les trois attributs.

## Webhooks

- Faille : événement de paiement cru sans signature vérifiée, ou vérifiée seulement si
  l'en-tête est présent.
- Pas une faille : signature vérifiée sur le corps brut ; objet relu chez le fournisseur par
  son id avant d'agir.
- Tient : vérifier la signature sur le corps brut avec le SDK du fournisseur
  (`stripe.webhooks.constructEvent`, `stripe.Webhook.construct_event`,
  `webhook.ConstructEvent`) ; pour GitHub ou Slack, HMAC SHA-256 comparé à temps constant, et
  horodatage récent pour Slack. Corps brut : `express.raw` sur cette route, `await req.text()`
  dans Next.js. Autre correctif valable : relire l'objet chez le fournisseur par son id avant
  d'agir.
- Ne tient pas : vérification sautée si l'en-tête manque ; signature calculée sur le JSON
  re-sérialisé ; échec de vérification journalisé puis ignoré.
- Test : sans signature, puis avec une fausse → 400 et aucun changement ; signature calculée
  dans le test avec un secret de test → traité.

## Injections : SQL, Mongo, commande, gabarit

- Faille : SQL bâti par `+`, f-string, `${}`, `%` ou `Sprintf` ; objet JSON passé tel quel à un
  filtre Mongo (`{"$ne": null}` comme mot de passe) ; commande passée à un shell ; valeur qui
  commence par `-` donnée à `git`, `curl` ou `tar` ; entrée rendue comme gabarit
  (`render_template_string`).
- Pas une faille : paramètres liés (`?`, `$1`, `%s` avec les valeurs à part, `$queryRaw` en
  gabarit balisé, `where(name: x)`) ; commande sans shell avec `--` avant les valeurs ; nom de
  colonne pris dans une liste blanche.
- Tient :
  - SQL : paramètres liés. Un nom de colonne, de table ou un sens de tri ne se lie pas : liste
    blanche.
  - Mongo : vérifier le type (chaîne attendue) avant le filtre, ou l'option de nettoyage de
    l'ODM (`sanitizeFilter` de Mongoose).
  - Commande : sans shell (`execFile`, `spawn` sans `shell: true`, `subprocess.run([...])`,
    `exec.Command(nom, args...)`), avec `--` avant les valeurs de l'utilisateur ; liste blanche
    si l'utilisateur choisit la commande.
  - Gabarit : l'entrée est une variable du gabarit, jamais le gabarit.
- Ne tient pas : échapper les apostrophes à la main ; liste noire de mots (`DROP`, `;`, `$`) ;
  des guillemets ajoutés autour d'une valeur passée au shell.
- Test : la charge (`' OR '1'='1`, `{"$ne": null}`, `--upload-pack=x`, `$(id)`) est traitée
  comme une valeur : aucune ligne de plus, connexion refusée, option refusée ou passée telle
  quelle.

## Chemins et téléversements

- Faille : chemin joint à une entrée sans vérifier qu'il reste dans le dossier
  (`filepath.Join` et `path.join` suivent `..` ; `os.path.join` et `path.resolve` repartent de
  la racine si l'entrée est absolue) ; HTML ou SVG téléversé servi en ligne sur le domaine de
  l'appli.
- Pas une faille : `filepath.Join(base, filepath.Clean("/"+p))`, `os.Root`,
  `send_from_directory`, `secure_filename`, `sendFile` avec `root`, nom généré par le serveur ;
  fichier servi en `attachment` ou depuis un autre domaine.
- Tient :
  - Chemin : résoudre le chemin complet et le dossier de base, puis vérifier que le premier
    reste sous le second, séparateur compris (`full.startsWith(base + path.sep)` après
    `path.resolve`, `Path(...).resolve().is_relative_to(base)`, `filepath.IsLocal`, `os.Root`).
    Archives : même contrôle pour chaque entrée (zip slip).
  - Téléversement : nom généré par le serveur, extension prise dans une liste blanche, taille
    bornée, stockage hors du dossier servi ; servir avec `Content-Disposition: attachment` et
    `X-Content-Type-Options: nosniff`, ou depuis un autre domaine.
- Ne tient pas : `replace('../', '')` (`....//` redevient `../`) ; contrôle avant le décodage
  de l'URL ; `startsWith(base)` sans séparateur (`/data/app` laisse passer
  `/data/app-secrets`) ; type MIME envoyé par le client.
- Test : dossier temporaire avec un fichier voisin ; `../voisin`, `..%2fvoisin` si le framework
  décode, et un chemin absolu → refus, le voisin n'est pas lu ; un fichier légitime → servi.

## XSS

- Faille : `dangerouslySetInnerHTML`, `v-html`, `|safe`, `{!! !!}`, `html_safe`,
  `template.HTML`, Markdown rendu avec son HTML brut, `href` fourni par l'utilisateur sans
  vérifier `http(s):`.
- Pas une faille : JSX, Jinja2, Django, Blade `{{ }}`, ERB `<%= %>` et Go `html/template`
  échappent seuls ; HTML passé par un nettoyeur maintenu (DOMPurify).
- Tient : afficher en texte. Si du HTML est voulu : nettoyeur maintenu (DOMPurify,
  `sanitize-html`, `nh3` en Python, bluemonday en Go, `sanitize` de Rails). Markdown : HTML
  brut désactivé, ou sortie nettoyée. Lien : seulement `http:`, `https:`, `mailto:`.
- Ne tient pas : retirer `<script>` (`<img onerror>` reste) ; échapper `<` et `>` mais pas les
  guillemets d'un attribut ; nettoyer à l'entrée alors qu'un autre chemin écrit en brut.
- Test : enregistrer `<img src=x onerror=alert(1)>` et un lien `javascript:alert(1)` → la
  sortie n'a ni attribut `onerror` ni lien `javascript:` ; un texte normal s'affiche.

## Redirections

- Faille : `redirect(next)` sans contrôle, ou contrôle `startsWith('/')`, que `//evil.com` et
  `/\evil.com` passent.
- Pas une faille : hôte comparé à une liste exacte ; Rails ≥ 7 avec `load_defaults` 7 ou plus
  (`raise_on_open_redirects`), sans `allow_other_host`.
- Tient : accepter un chemin relatif (commence par `/`, second caractère ni `/` ni `\`) ; ou
  analyser l'URL avec une base et comparer son origine à une liste exacte. Sinon, l'accueil.
- Test : `//evil.com`, `/\evil.com`, `https://evil.com`, `https://app.com.evil.com` →
  accueil ; `/tableau` → suivi.

## SSRF

- Faille : URL fournie par l'utilisateur et appelée par le serveur (aperçu de lien, import,
  webhook sortant, avatar), avec une liste noire ou rien.
- Pas une faille : liste blanche d'hôtes ; IP vérifiée à la connexion et redirections coupées ;
  appel fait par le navigateur.
- Tient : liste blanche d'hôtes quand c'est possible. Sinon, vérifier l'IP résolue au moment
  de la connexion (Go : `net.Dialer.Control` ; Node : option `lookup` de l'agent HTTP), et
  refuser boucle locale, réseaux privés, lien local (`169.254.0.0/16`, `fe80::/10`),
  `100.64.0.0/10`, `fc00::/7`, `0.0.0.0/8`. Couper les redirections, ou revérifier chaque saut.
  Seulement `http` et `https`.
- Ne tient pas : liste noire de noms (`localhost`, `127.0.0.1`) ; IP vérifiée avant l'appel
  puis résolue de nouveau par le client HTTP (rebinding DNS) ; redirections suivies ; formes
  d'IP exotiques (`2130706433`, `[::ffff:127.0.0.1]`, `0`).
- Test : serveur de test local ; son URL en `127.0.0.1`, en `localhost`, et par une
  redirection depuis un hôte permis → refus.

## CORS, CSRF, WebSocket

- Faille : origine renvoyée telle quelle avec `credentials: true` ; `CheckOrigin` qui rend
  `true` ; GET qui écrit, ou cookie `SameSite=None` sans jeton CSRF.
- Pas une faille : `*` sans identifiants ; auth par en-tête `Authorization` et non par cookie.
- Tient :
  - CORS : liste exacte d'origines, `Vary: Origin`, jamais `null`.
  - CSRF avec une auth par cookie : `SameSite=Lax` ou `Strict`, aucune écriture sur un GET, et
    la protection du framework (Django, Laravel, Rails ; Go ≥ 1.25 :
    `http.CrossOriginProtection`).
  - WebSocket : `CheckOrigin` contre une liste d'origines, ou jeton dans le premier message au
    lieu du cookie.
- Ne tient pas : origine comparée par `endsWith`, `includes` ou une regex sans ancres.
- Test : `Origin: https://evil.example` → aucun `Access-Control-Allow-Origin` renvoyé, ou
  upgrade refusé (403) ; origine permise → acceptée.

## Journaux et erreurs

- Faille : corps de la connexion, en-tête `Authorization` ou URL à jeton écrits dans les
  journaux ; trace ou erreur SQL renvoyée au client.
- Pas une faille : champs masqués ; trace seulement en développement.
- Tient : masquer au niveau du logger (champs `password`, `token`, `authorization`, `cookie`,
  `secret`) plutôt qu'à chaque appel ; au client, un message générique ; la trace en
  développement seulement.
- Test : connexion avec un mot de passe connu, journaux capturés → il n'y figure pas ; erreur
  provoquée → la réponse ne contient pas de trace.

## Supabase et Firebase

- Faille : table sans `enable row level security`, policy `using (true)` ; règle `if true`, ou
  `if request.auth != null` sur les données de tous.
- Pas une faille : policy sur `auth.uid()` ; règle qui compare au propriétaire.
- Tient :
  - Supabase : une migration qui active la RLS et pose des policies
    `using (auth.uid() = user_id)` et `with check (auth.uid() = user_id)` ; la clé
    `service_role` ne sert que côté serveur.
  - Firebase : règles qui comparent au propriétaire (`request.auth.uid ==
    resource.data.ownerId`, et `request.resource.data.ownerId == request.auth.uid` à la
    création).
- Test : celui du projet s'il en a un (émulateur Firebase, pgTAP) ; sinon, dis dans `summary`
  comment vérifier.
