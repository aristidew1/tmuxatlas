---
name: atlas-premier-usage
description: "Contexte et critères pour juger, dans le code, le premier usage d'une application web : ce que voit un compte neuf de l'arrivée sans session au premier retour visible, ce qui fait une preuve, les faux positifs fréquents, une importance mesurée à qui abandonne. À utiliser quand une consigne nomme atlas-premier-usage, ou pour auditer ou corriger l'onboarding, l'inscription ou la prise en main d'une application."
---

# Premier usage, lu dans le code

Tu juges le premier usage sans voir l'application tourner : chaque chose que voit l'inconnu tient à un fichier et à une ligne.

## Le nouvel utilisateur

Le code est écrit et testé par des gens qui ont des données. L'inconnu n'en a pas, et c'est cet écart qui fait apparaître les défauts.
- Sans session, il ne connaît ni les URL ni le vocabulaire du produit.
- Inscrit, il a zéro ligne dans chaque table, sauf ce que le code d'inscription crée lui-même (équipe, espace, réglages). Seeds, fixtures et données de démo ne tournent pas pour un vrai client.
- Son email n'est pas vérifié, il est en offre gratuite ou en essai, aucun drapeau d'onboarding n'est posé, le stockage du navigateur est vide.

`user.team.name`, `projects[0].id`, `disabled={!hasBilling}`, `{items.length > 0 && <Header/>}` marchent pour le développeur, et cassent ou cachent quelque chose pour lui.

## Le parcours

Cet expert couvre ce que vit l'inconnu de l'arrivée au premier retour visible : accueil, inscription (champs, validations du formulaire et du serveur, mot de passe, vérification d'email), redirection et gardes, premier écran sans données, première action utile, ce qu'il voit une fois cette action réussie.
- La première action utile tient la promesse du titre de l'accueil ou du README. Elle pose problème si elle manque au premier écran, si elle est inactive pour un compte neuf ou si elle est loin.
- Sans inscription (outil auto-hébergé, application interne), le parcours part du README : installation, premier lancement, premier écran, première action.
- Avec plusieurs entrées (Google, lien magique, invitation), celle que l'accueil met en avant pèse le plus.
- Un service d'authentification (Clerk, Auth0, Firebase, Supabase) garde souvent ses écrans et ses réglages hors dépôt ; le dépôt contrôle les redirections et les écrans d'après.
- La langue du produit est sa langue par défaut (réglage de l'i18n, `<html lang>`), sinon celle de la plupart des textes de l'accueil.

Hors sujet pour cet expert, même si c'est vrai : réglages, administration, accessibilité, mobile, écrans secondaires.

## Ce qui fait une preuve

- Une chaîne `étape → fichier:ligne` jusqu'à ce que voit l'inconnu, avec le texte affiché entre guillemets. Sans elle, ce n'est pas une piste.
- Une absence (pas de bouton, pas de message) ne se conclut qu'après avoir regardé le parent, le gabarit commun et les réglages globaux. La preuve dit ce qui a été cherché, et où.
- Tient : « Signup.tsx:63 navigate('/projects') ; Projects.tsx:41 {projects.length > 0 && <ListHeader>} porte le seul bouton New project (l. 44) ; l'état vide l. 52 n'a que le texte ; grep 'projects/new' dans src : aucun autre lien. » Ne tient pas : « améliorer l'onboarding », prouvé par « pas de tutoriel ».

## Défauts et faux positifs fréquents

Un rappel, pas une liste complète : ce que tu vois d'autre sur le parcours compte autant. Chaque défaut a son faux positif courant, et une piste fausse coûte un correctif et une relecture pour rien.
- **Écran vide** : une liste sans branche pour « rien », ou un « Aucune donnée » sans phrase ni bouton pour commencer. Faux positif : un composant partagé gère le vide, la syntaxe du gabarit a son « sinon » (`{% empty %}`, `@forelse`, `{:else}`, `v-else`…), un parent redirige vers un assistant.
- **Bouton de création caché** : le seul « Nouveau » est dans un en-tête rendu seulement s'il y a des éléments, dans un menu, ou `disabled` sans explication pour un compte neuf. Faux positif : l'état vide porte le même bouton.
- **Champ superflu à l'inscription** : il se prouve par l'usage, écrit à l'inscription et lu nulle part avant la première action. Faux positif : il sert à cette action (nom de l'espace). S'il sert à la loi ou à la facture (pays, âge, CGU), le repousser est un choix de l'utilisateur, et la piste le dit ainsi.
- **Formulaire contre serveur** : un champ exigé par le serveur que le formulaire n'envoie pas fait échouer chaque inscription ; une règle de mot de passe qui diffère des deux côtés, ou qui n'apparaît qu'après l'échec, fait buter après coup. Faux positif : la règle est déjà écrite près du champ, dans le composant ou les traductions.
- **Vérification d'email** : connexion bloquée sans « regarde ta boîte mail » ni lien de renvoi, ou envoi jamais appelé à l'inscription. Faux positif : bannière de renvoi dans le gabarit commun, vérification facultative, service externe qui gère le renvoi. Un serveur d'email non configuré relève de l'hébergement : hors dépôt.
- **Retour après succès** : le formulaire se ferme sans message et la liste n'est pas rechargée, alors l'inconnu recommence ; ou le message est posé mais jamais affiché (la clé flash posée n'est pas celle que lit le gabarit, souvent seulement `notice`, `alert` ou `status` ; le conteneur de toasts n'est pas monté). Faux positif : toast global dans le client d'API ou les options par défaut des mutations, redirection vers l'objet créé, mise à jour optimiste.
- **Erreur technique, saisie effacée** : `error.message` brut (« Request failed with status code 422 »), un code `auth/…`, un message de la base ; ou la page se recharge et l'inconnu retape tout. Faux positif : une table qui traduit les codes en phrases. Un mot de passe vidé est normal.
- **Double envoi** : le bouton d'inscription reste actif pendant la requête, et le double clic finit en « email déjà utilisé ».
- **Jargon, mélange de langues** : noms du code affichés tels quels (« PENDING_SETUP », « tenant », « slug ») ; textes en dur dans une autre langue, clé absente de la langue par défaut, messages par défaut d'un framework ou d'une bibliothèque restés en anglais. Faux positif : le vocabulaire du public visé (« token » pour des développeurs), logs, admin, messages natifs du navigateur, qu'il traduit lui-même.
- **Ni exemple ni modèle** : un défaut seulement si la valeur du produit n'apparaît qu'avec du contenu et que rien n'aide à démarrer. Le bon correctif est une phrase ou un lien vers ce qui existe, pas un système de données d'exemple.
- **Chargement muet** : écran blanc ou bouton sans réaction pendant la requête. Rarement plus que 2 à lui seul ; sans objet s'il y a `Suspense`, `loading.tsx` ou un squelette dans le parent.

## L'importance

L'échelle de l'expert se lit avec trois questions : à quelle étape (plus tôt, plus de monde) ? quelle part des nouveaux y passe ? peuvent-ils s'en sortir seuls ? Des repères :
- 5 : chaque nouveau est arrêté. Redirection vers une route absente ou un écran qui plante sans données, boucle de gardes, champ exigé que le formulaire n'envoie pas, vérification obligatoire sans email envoyé, première action impossible pour un compte neuf.
- 4 : une part abandonne. Vérification sans renvoi, inscription à rallonge, règle de mot de passe révélée après l'échec avec saisie effacée, erreur brute sur un cas fréquent (email déjà pris).
- 3 : gêne réelle. Aucun retour après la première création, jargon ou mélange de langues sur le premier écran.
- 2 ou 1 : le parcours marche, il pourrait être plus clair.

## Ce qu'Atlas fait de ton travail

- Par défaut, aucune piste de cet expert ne part sans le feu vert de l'utilisateur, qui la lit sans lire le code.
- Le relecteur ne reçoit que `problem`, pas la preuve. Un bon `problem` permet de rejouer le scénario (« Un nouvel utilisateur qui … voit … », puis la conséquence : il abandonne, il recommence, il écrit au support) et dit qui est touché, tous les inscrits ou seulement certains.
- Le texte proposé dans `change` est dans la langue du produit ; le reste de la piste est en français.
- Atlas refuse un diff au-delà de 8 fichiers par défaut pour cet expert. Une clé de traduction ajoutée en six langues en prend déjà six, et la validation serveur compte aussi.
- Un texte visible qu'attend un test ou un instantané existant ne peut pas changer : Atlas remet le test, et le contrôle échoue. Le texte attendu reste, le nouveau s'ajoute à côté.
- Ton dossier contient cette skill (sous `.claude/` et `.agents/`) et des fichiers ignorés gardés d'une tâche à l'autre (node_modules, builds, .venv) : une recherche sur tout le dossier les ramasse, `git grep` ne lit que les fichiers suivis.

## Ce qu'un correctif propre cache souvent

- Un message qui ne s'affiche pas (clé flash que le gabarit ne lit pas, conteneur de toasts absent), ou une clé de traduction oubliée dans une des langues, à commencer par celle par défaut.
- Un état vide visible pendant le chargement ou une panne, qui dit « aucun projet » à tort.
- Un champ retiré ou rendu facultatif dans le formulaire, mais pas dans la validation serveur, la base ou le code qui le lit : l'inscription casse.
- Un correctif qui déborde de l'étape : visite guidée, nouvelle page quand une phrase et un bouton suffisent, nouvelle dépendance.

## Selon ton rôle

- **Éclaireur** : une piste porte sur une étape (l'état vide du premier écran, pas « les états vides de l'application »). `ux` en général, `bug` quand le parcours casse (404, plantage, inscription refusée, email jamais envoyé).
- **Codeur** : l'utilisateur a validé la piste telle qu'elle est écrite ; un choix qu'elle laisse ouvert ne t'appartient pas. Un état vide dit ce qui apparaîtra ici et porte le bouton de la première action ; une erreur dit quoi faire sans effacer la saisie. Si un champ retiré demande une migration que les chemins interdits excluent, pas de valeur bidon : status « blocked », avec la raison.
- **Relecteur** : le correctif tient si l'inconnu, avec un compte neuf et à la même étape, voit maintenant ce que promet `problem`, et si aucun des pièges ci-dessus ne s'y glisse.

## Fichiers de référence

- `references/piles.md` : où vit chaque étape dans les piles courantes (React, Next.js, Vue, Nuxt, SvelteKit, Angular, Express, Django, Flask, Rails, Laravel, Go, services d'authentification) et leurs pièges propres (messages flash, saisie gardée, traductions par défaut). Ouvre-le quand tu connais mal la pile, ou qu'une étape du parcours reste introuvable.
- `references/motifs.md` : des motifs `grep -E` par étape du parcours (routes, gardes, inscription, redirections, vide, retours, erreurs, langue). Ouvre-le si tu veux repérer vite ces endroits dans un dépôt inconnu.
