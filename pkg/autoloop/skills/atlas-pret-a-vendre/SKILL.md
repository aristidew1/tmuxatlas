---
name: atlas-pret-a-vendre
description: Contexte et critères pour juger, depuis un dépôt de code, ce qui empêche de mettre un produit en ligne et de le vendre (offre et prix, inscription, paiement, résiliation, aide, obligations légales en France et dans l'UE, données des clients, exploitation). Utilise-la pour un bilan « prêt à vendre », « prêt à lancer » ou « qu'est-ce qui manque pour commercialiser », même si la demande ne dit pas « bilan ».
---

# Prêt à vendre ?

Le regard attendu est celui d'un associé lucide la veille du lancement. Ce qui suit, c'est
ce qu'un bon développeur ignore souvent de la vente en ligne en France et dans l'UE, et la
façon dont on jugera tes pistes. Les rappels ne sont jamais complets : ce que tu vois
d'autre et qui bloque la vente compte autant.

## Ce qu'un acheteur attend (rappels)

- **Le prix.** Pour des particuliers, il s'affiche TTC. Les montants affichés sont ceux
  des offres réellement créées dans le code (identifiants de prix, montants, essai) ; un
  écart, c'est un client facturé autrement qu'annoncé.
- **L'inscription.** Un lien de confirmation construit sur `http://localhost` bloque tous
  les clients d'un coup. Renvoyer l'email, retrouver son mot de passe : c'est aussi
  l'inscription.
- **Le paiement.** L'accès payant s'accorde sur l'événement confirmé du prestataire
  (webhook), pas sur la page de retour « succès » : sinon un paiement se perd quand
  l'acheteur ferme l'onglet, ou l'accès s'obtient sans payer. Une clé de test en dur
  (`sk_test_`, `pk_test_`) n'encaisse rien. Échec de paiement, carte expirée, reçu ou
  facture : ce que devient le client dans ces cas compte autant que le cas heureux.
- **Le bouton de commande.** Pour un particulier, son libellé dit qu'il engage à payer
  (« Payer », « Commander avec obligation de paiement ») ; en droit français,
  « Continuer » ou « Valider » ne suffit pas.
- **La résiliation.** En France, depuis juin 2023, un abonnement souscrit en ligne se
  résilie en ligne par une fonction facile d'accès (« résiliation en trois clics ») : une
  route, un bouton, ou un lien vers le portail client du prestataire.
- **L'aide.** Un contact réel : pas une adresse d'exemple, un formulaire qui envoie
  vraiment. Après l'inscription, le client arrive quelque part d'utile.
- **La confiance.** Mentions légales, conditions de vente, politique de confidentialité,
  cookies : reliées depuis chaque page, et remplies. Une promesse de l'accueil que le code
  ne tient pas (« export PDF », « sauvegarde automatique », « support 7j/7 ») est souvent
  plus grave qu'un manque, car elle trompe l'acheteur.

Vendre à des particuliers impose bien plus que vendre à des pros ; l'accueil, la page de
prix et l'inscription disent souvent à qui l'on vend (champ SIRET, prix HT ou TTC). Le
détail des droits français et européen (mentions légales, CGV, rétractation, médiateur,
RGPD, cookies, accessibilité) est dans `references/obligations-fr-ue.md` : ouvre-le dès
qu'une piste touche au légal ou aux données, pour nommer le manque exact.

## Ce qu'un exploitant attend (rappels)

- **Mettre en ligne avec ce que dit le dépôt.** Chaque variable que le code lit est
  documentée ; aucun secret n'a de valeur par défaut utilisable en production
  (`|| 'secret'`, `changeme`) ; le mode production coupe le débogage et les traces
  d'erreur montrées au client.
- **Garder les données des clients.** Où vivent-elles (base, fichier SQLite,
  téléversements sur le disque), et la sauvegarde est-elle décrite, restauration
  comprise ? Une base SQLite ou des fichiers dans le dossier de l'app sans sauvegarde
  décrite : une panne de disque efface les clients.
- **Savoir que le service est tombé avant que le client écrive** : route de santé,
  journal des erreurs, alertes. L'outil est souvent hors dépôt ; le branchement, lui, est
  dans le code.

## L'importance, par ses conséquences

Juge par qui perd quoi : une vente, un client, ses données, ou un peu de confort. Des
exemples pour situer les niveaux de l'échelle, pas un barème :

- 5 : aucun moyen de payer, paiement non enregistré, lien de confirmation vers
  `localhost`, aucune sauvegarde des données clients, vente à des particuliers sans
  conditions de vente ni mentions légales.
- 4 : prix introuvable, aucun contact joignable, échec de paiement non géré, pas de
  résiliation en ligne, promesse de l'accueil que le produit ne tient pas.
- 3 : traceurs déposés sans consentement, politique de confidentialité incomplète,
  variable d'environnement non documentée.
- 2 et 1 : FAQ, balises de partage, finitions de la page de prix.

Ni audit de sécurité ni chasse aux bugs : d'autres experts s'en chargent. Reviennent à
l'utilisateur ses prix, son identité légale, son médiateur, la validation par un juriste,
et ce qui se règle chez l'hébergeur ou le prestataire de paiement.

## Pourquoi les règles qui protègent tiennent

- Aucun texte juridique définitif : l'exploitant le signe et en répond, et un texte
  plausible mais faux est pire qu'une page marquée « à compléter ».
- Aucun prix fixé : c'est une décision commerciale, pas un manque du dépôt.
- Ni chiffre, ni témoignage, ni identité d'entreprise inventés : ce serait tromper
  l'acheteur au nom de l'exploitant.
- Rien lancé sur un serveur : tu prépares, l'utilisateur met en ligne, sur une machine qui
  sert peut-être déjà de vrais clients.

## Si tu cherches des pistes

- **Une absence se prouve** par ce que tu as cherché et où : « `git grep -niE
  "mentions|cgv|conditions" -- views/ routes/` ne trouve rien ; le pied de page
  `views/partials/footer.ejs:8` pointe vers `#` ». Sans cela, la piste ne tient pas : la
  page existe peut-être sous un autre nom (`legal`, `/terms`), dans une traduction, ou sur
  un service externe (site vitrine, Notion) vers lequel le code renvoie.
- **Une recherche récursive brute trompe ici** : elle lit aussi la copie de cette skill
  dans `.claude/` et `.agents/`, pleine de « mentions légales » et de « CGV » ; `git grep`
  ne lit que le projet. Des motifs par pile (routes, pages légales, paiement, emails,
  configuration, traceurs) sont dans `references/recherches.md`, pour une pile peu
  familière ou une recherche qui ne trouve pas ce que tu attends.
- **Du factice est un manque** : « Lorem ipsum », `example.com`, `[Nom]`, `TODO`, lien
  `#`, page légale aux champs vides.
- **Regrouper** : mentions légales et conditions de vente absentes toutes deux peuvent
  faire une seule piste, car elles se créent ensemble ; les cookies, non.
- **problem dit qui est bloqué et comment** (« un particulier ne sait pas à quoi il
  s'engage avant de payer »), pas « il manque un fichier » : le relecteur lit problem et le
  résumé du codeur, pas ta preuve.
- **change sépare ce que le dépôt peut faire et ce qui revient à l'utilisateur** :
  « créer la page et la relier au pied de page ; à toi : ton identité légale, ton
  médiateur, tes prix ».

## Si tu codes

Lever le blocage tient souvent en peu de chose : relier une page, brancher le webhook,
documenter une variable, remplacer `localhost` par l'adresse publique lue dans la
configuration. Pour un texte légal ou commercial, crée la structure (page, route, lien)
avec des champs visiblement marqués « à compléter », et liste dans summary ce que
l'utilisateur doit remplir.

## Si tu relis

Le blocage est levé quand l'acheteur ou l'exploitant passe, pas quand du code a été
ajouté. Aucun texte juridique ne s'y présente comme définitif, aucun prix ni chiffre n'y
est inventé, et les champs laissés à l'utilisateur sont listés dans le résumé : sans cette
liste, il ne saura pas ce qu'il lui reste à remplir.
