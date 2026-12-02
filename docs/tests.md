# Des tests qui tiennent

Un test vérifie un comportement, pas la vitesse ou l'état de la machine. Les tests
tournent aussi pendant que des agents de boucle travaillent, puisque la commande de
contrôle d'une boucle est souvent `go test` ou `npm test`. Une machine chargée doit donc
ralentir les tests, jamais les faire échouer. Un test qui échoue au hasard finit ignoré,
et le jour où il signale un vrai problème, personne ne le croit.

## Le temps

- **Pas d'horloge réelle dans une assertion.** Un écran qui affiche « il y a 10 s »
  calculé depuis `Date.now()` au chargement du fichier affiche « il y a 11 s » sur une
  machine lente.
  - Côté web, `freezeClock()` (`web/src/test/clock.ts`) fige `Date` pour tout le fichier.
    Seule `Date` est simulée : `waitFor` et `findBy` marchent toujours.
  - Côté Go, l'heure s'injecte (`Options.Now`), ou se fixe sur un fichier avec
    `os.Chtimes`.
- **Pas de budget en millisecondes.** « Moins de 200 ms » mesure la machine, pas le code.
  Ce qui casse vraiment, c'est l'algorithme : mesure une propriété sur la même machine, au
  même moment. Par exemple, quatre fois plus de données doivent prendre environ quatre
  fois plus de temps. Ajoute une borne absolue large contre un ralentissement extrême.
- **Attendre une condition, pas une durée.** En Go, une boucle avec une échéance large
  (`waitFor`), jamais un `time.Sleep` fixe suivi d'une assertion. Côté web, `findBy` et
  `waitFor` attendent jusqu'à 5 s, et un test peut durer jusqu'à 30 s (`vite.config.ts`).
  Attendre plus longtemps ne change aucune assertion : un écran cassé échoue simplement
  plus tard.
- **Pas d'identifiant tiré de l'heure seule.** L'heure de modification d'un fichier est
  arrondie au tic d'horloge du système de fichiers, de quelques millisecondes. La version
  d'un fichier de l'explorateur porte donc aussi une empreinte de son contenu.

## Les ressources

- **Un serveur HTTP de test s'arrête vite.** Avant de l'arrêter, ferme les connexions
  inactives du client (`http.DefaultClient.CloseIdleConnections()`). Sinon, une connexion
  ouverte d'avance et jamais utilisée fait attendre l'arrêt jusqu'à 5 s.
- Chaque test a son serveur tmux (`TMUX` vidé, `TMUX_TMPDIR` temporaire) et ses dossiers
  temporaires. Il ne touche jamais la prod.

## L'environnement

- **Un test qui ne peut pas tourner ici le dit** : `t.Skip` avec la raison et la façon de
  le lancer, plutôt qu'un échec qui n'apprend rien.
  - Le terminal sudo refuse de tourner en root. Ses tests sont sautés en root, et
    tournent depuis un compte sans privilège.
  - L'audit de sécurité ne regarde que les comptes humains. Ses tests tournent depuis un
    tel compte, ou en root, qui donne au compte de test un UID distinct.
- **Un test sauté n'est pas un test réussi.** Avant une PR qui touche ces paquets, lance
  aussi leurs tests sous l'autre compte.

## Avant de dire qu'un test est bon

- **Un test de régression échoue sur l'ancien code.** Vérifie-le une fois, par exemple
  dans un `git worktree` de la branche de base.
- **Il passe de façon répétée et sous charge** :
  - en Go, `go test -count=20 -run 'TestX' ./pkg/x/` ;
  - côté web, trois `npx vitest run` lancés en même temps.

Le banc des skills suit les mêmes règles : chemins neutres, contrôle des fuites,
notation à l'aveugle. Voir [skills-charte.md](skills-charte.md) et le README du banc.
