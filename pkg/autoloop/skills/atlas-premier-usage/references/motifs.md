# Motifs de recherche par étape du parcours

Des outils, pas un ordre de lecture. Les motifs marchent avec `grep -E`, sans tenir compte de la casse.

Ton dossier garde d'une tâche à l'autre des fichiers ignorés par git (node_modules, builds, .venv), et cette skill elle-même sous `.claude/` et `.agents/`, qui contient tous ces motifs. Pour ne pas en être noyé :
- `git grep -niE '<motif>' -- <dossier> ':!*.test.*' ':!*.spec.*'` ne lit que les fichiers suivis par git ;
- sinon `grep -rniE '<motif>' --exclude-dir=node_modules --exclude-dir=.git --exclude-dir=dist --exclude-dir=build --exclude-dir=vendor --exclude-dir=.claude --exclude-dir=.agents --exclude='*.test.*' --exclude='*.spec.*' <dossier>` ;
- `rg -n -i -e '<motif>' <dossier>`, si `rg` est installé, fait la même chose plus vite : il saute ce qu'ignore le `.gitignore` et les dossiers cachés.

`-l` ne donne que les noms de fichiers.

```
routes   <Route |createBrowserRouter|routes: ?\[|path: ?./|\.(get|post)\(./|HandleFunc\(|@app\.route|urlpatterns|^ *root |Route::
gardes   middleware|proxy\.ts|beforeEach|canActivate|Protected|RequireAuth|login_required|authenticate_user!|isAuthenticated
inscri   sign.?up|register|inscri|create.?account|créer.{0,12}compte
après    navigate\(|router\.(push|replace)|redirect|location\.href|LOGIN_REDIRECT_URL|after_[a-z_]*path_for|HOME ?=|callbackUrl|returnTo|newUser|afterSign|SIGN_UP_
champs   <input|<select|register\(.|v-model|required|z\.object|yup\.object|permit\(|fields ?=|validate\(
mdp      minLength|min_length|\.min\([0-9]|min:[0-9]|Password::|PASSWORD_VALIDATORS|password_length|isLength|Length\(min
email    verif|confirm(ed|ation)|email_verified|MustVerifyEmail|confirmable|EMAIL_VERIFICATION|resend|renvoy
vide     length ?={2,3} ?0|length < 1|![a-z_.?]+\.length|isEmpty|\.(empty|blank|none)[?]|@forelse|@empty|[{]% empty|[{]%-? else|[{]:else[}]|[{][{]else[}][}]|v-else|EmptyState|empty.?state|nothing yet|aucun|pas encore
retour   toast|snackbar|notif|flash|message\.success|messages\.(success|info)|->with\(|onSuccess|invalidateQueries|refetch|revalidate|router\.refresh
erreurs  err(or)?\.message|response\.data|statusText|went wrong|erreur est survenue|reset\(|location\.reload|old\(
attente  isLoading|isPending|loading|Suspense|fallback=|skeleton|spinner|disabled=
langue   <html lang|defaultLocale|fallbackLng|fallbackLocale|LANGUAGE_CODE|default_locale|APP_LOCALE
```
