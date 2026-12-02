# Motifs de recherche, par pile

Des outils, pas un parcours. Ce qui compte pour la vente se lit dans les pages publiques,
les gabarits, les routes, l'intégration du paiement, les emails, la configuration et le
README ; ces motifs aident à les trouver quand la pile est peu familière.

Ce sont des expressions régulières étendues, pour `git grep -niE '<motif>'`. `git grep`
ne lit que les fichiers suivis par git : ni dépendances, ni builds, ni la copie de cette
skill dans `.claude/` et `.agents/`, qu'une recherche récursive brute retrouverait.
L'outil de recherche de ton CLI convient aussi s'il ignore ce que git ignore.

## Routes et pages publiques

| Pile | Où regarder | Motif |
|---|---|---|
| Express, Fastify | `app.js`, `server.js`, `routes/` | `(app|router)\.(get|post|use)\(` |
| Next.js | `app/**/page.*`, `pages/` | noms de dossiers = adresses |
| Nuxt, SvelteKit, Astro | `pages/`, `src/routes/`, `src/pages/` | noms de fichiers = adresses |
| Django | `urls.py`, `templates/` | `path\(|re_path\(` |
| Flask, FastAPI | modules Python | `@(app|router|bp)\.(route|get|post)` |
| Laravel | `routes/web.php`, `resources/views/` | `Route::(get|post|view)` |
| Rails | `config/routes.rb`, `app/views/` | `get |resources |root ` |
| Go | `main.go`, `cmd/`, `internal/` | `HandleFunc\(|\.(Get|Post|Handle)\("/` |

Le gabarit commun (en-tête, pied de page), où manquent souvent les liens légaux et le
contact, ou bien où ils pointent vers `#` : `layout|base\.html|_footer|footer\.|partials/`.

## Pages légales et contact

`mentions|legal|cgv|cgu|conditions|terms|privacy|confidentialit|cookies|rgpd|gdpr|contact|support|aide|help|faq|mediat`

Les traductions aussi : `locales/`, `i18n/`, `lang/`, `messages/*.json`.

## Contenu factice

`lorem|ipsum|example\.(com|org)|\[nom|\[à compléter|votre entreprise|xxx|todo|coming soon|bientôt`

## Paiement

- Intégration : `stripe|paddle|lemon.?squeezy|mollie|paypal|braintree|chargebee|checkout|subscription|abonnement`
- Webhooks : `webhook|constructEvent|signature|checkout\.session\.completed|invoice\.(paid|payment_failed)|customer\.subscription\.(updated|deleted)`
- Activation de l'accès : `plan|is_?paid|premium|subscription_status|active_until|trial`
- Clés en dur : `sk_(test|live)_|pk_(test|live)_|whsec_`
- Résiliation : `cancel|resili|billing_?portal|customer_?portal`

## Emails transactionnels

- Envoi : `nodemailer|sendgrid|mailgun|postmark|resend|ses|smtp|send_?mail|mail\(`
- Gabarits : `emails?/|mail/|templates/.*(welcome|bienvenue|reset|verify|confirm|invoice|facture)`
- Liens cassés : `localhost|127\.0\.0\.1|http://[a-z]` dans les gabarits et dans le code
  qui construit les liens (`BASE_URL|APP_URL|PUBLIC_URL|origin`).

## Configuration et exploitation

- Variables lues : `process\.env\.|os\.environ|os\.getenv|getenv\(|env\(`, à comparer
  avec `.env.example`, `.env.sample`, le README et la configuration de déploiement.
- Secrets par défaut : `\|\| ?['"]|default=['"]|changeme|secret['"]|password['"]`
- Données sur disque : `\.sqlite|\.db['"]|uploads?/|multer|diskStorage|fs\.write`
- Sauvegardes : `backup|sauvegard|dump|restore|restaur|litestream|pg_dump`
- Santé et erreurs : `health|healthz|status|sentry|bugsnag|rollbar|uncaught|errorHandler`
- Déploiement : `Dockerfile|docker-compose|fly\.toml|render\.yaml|Procfile|vercel\.json|\.github/workflows`

## Traceurs

`gtag|googletagmanager|google-analytics|fbq\(|connect\.facebook|hotjar|clarity\.ms|plausible|matomo|posthog|segment`

Un tel script dans le gabarit commun, sans condition de consentement autour : le
consentement manque, sauf Plausible ou Matomo configuré en mesure exemptée.
