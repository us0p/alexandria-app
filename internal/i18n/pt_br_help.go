package i18n

// ptBRHelp holds the explanations: the "?" definitions of the domain terms
// (help.<term>.title and help.<term>.text) and the "Como funciona" page
// (how.*). The definitions come from CONTEXT.md, said from the user's side.
// The text may carry <code>; templates print it with th.
func ptBRHelp() Catalog {
	return Catalog{
		"help.label": "O que é {term}?",
		"help.more":  "Saiba mais",

		"help.library.title":  "Biblioteca",
		"help.library.text":   "A pasta de notas em Markdown que você escreve e mantém com as suas próprias ferramentas. O app só lê dela e só muda um arquivo depois que você aprova.",
		"help.scan.title":     "Verificação",
		"help.scan.text":      "O app olha a pasta e vê quais notas entraram, mudaram ou saíram desde a última vez. Só essas são processadas de novo.",
		"help.notes.title":    "Notas",
		"help.notes.text":     "Cada arquivo Markdown da sua Biblioteca, com um assunto. Você escreve as notas; as perguntas ficam com o app e nunca são escritas nelas.",
		"help.topic.title":    "Tópico",
		"help.topic.text":     "Uma etiqueta da nota. Uma nota pode ter vários Tópicos; as pastas só organizam arquivos e não contam como Tópico.",
		"help.claim.title":    "Afirmação",
		"help.claim.text":     "Uma frase curta de fato que o app tira de uma nota, ligada ao trecho de onde saiu. As perguntas e a medida do que você sabe partem das Afirmações.",
		"help.mature.title":   "Afirmação consolidada",
		"help.mature.text":    "Uma Afirmação que você já guardou por tempo suficiente para a repetição espaçada marcá-la com semanas de intervalo. É a medida honesta do que você aprendeu.",
		"help.gap.title":      "Lacuna",
		"help.gap.text":       "Um link para uma nota que ainda não existe, como <code>[[pilha]]</code> sem um <code>pilha.md</code>. O app encontra a cada verificação da pasta. Escrever a nota fecha a Lacuna.",
		"help.warnings.title": "Avisos",
		"help.warnings.text":  "Pontos em que uma nota não segue o formato que o app espera, como falta de id ou de título. A correção sugerida vai para Mudanças pendentes.",

		"help.review.title":       "Revisão diária",
		"help.review.text":        "As perguntas que a repetição espaçada diz que estão na hora de rever hoje. Você responde com suas palavras e o app corrige, explicando o erro e apontando a nota.",
		"help.blocks.title":       "Blocos",
		"help.blocks.text":        "A Revisão diária vem em blocos de 10 perguntas, para você poder parar no meio. Concluir um bloco com pelo menos uma resposta já vale o dia para a Sequência e rende XP.",
		"help.streak.title":       "Sequência",
		"help.streak.text":        "Quantos dias seguidos você concluiu pelo menos um exercício com pelo menos uma resposta de verdade: um bloco da Revisão diária, um Desafio jogado até o fim ou uma Sessão de foco. Um dia sem nada feito quebra a Sequência, mesmo que nada estivesse para hoje.",
		"help.freeze.title":       "Congelar sequência",
		"help.freeze.text":        "Um item da Loja que protege a Sequência de um dia perdido, em que você não concluiu nenhum exercício. Custa 300 Moedas, é usado sozinho quando você falta, e você guarda no máximo dois.",
		"help.xp.title":           "XP",
		"help.xp.text":            "Pontos que você ganha ao concluir sessões: 20 por bloco da Revisão diária e o valor do nível em Desafios. Acertar uma pergunta isolada não dá XP.",
		"help.coins.title":        "Moedas",
		"help.freeze_item.title":  "Congelar sequência",
		"help.freeze_item.text":   "Protege a Sequência num dia perdido. É usado sozinho, no primeiro dia em que você não conclui nenhum exercício (um bloco da Revisão diária, um Desafio ou uma Sessão de foco), mesmo que nada estivesse para hoje. Você pode ter até 2.",
		"help.coins.text":         "Moeda que você ganha ao concluir um nível de Desafio pela primeira vez, com Conquistas e com Missões do dia. Você gasta na Loja; não tem relação com o XP.",
		"help.missions.title":     "Missões do dia",
		"help.missions.text":      "Três metas por dia que rendem Moedas. A primeira é sempre concluir a Revisão diária; as outras duas mudam por dia, e você pode trocar uma.",
		"help.achievements.title": "Conquistas",
		"help.achievements.text":  "Marcos que valem Moedas uma única vez. Premiam constância, domínio e Lacunas fechadas, nunca volume.",
		"help.topic_level.title":  "Nível do Tópico",
		"help.topic_level.text":   "Quanto você sabe de um Tópico, de 1 a 5, pela parte das Afirmações dele que estão consolidadas. Adicionar notas pode baixar o nível.",

		"help.recheck.title":      "Reconferir",
		"help.recheck.text":       "Uma pergunta que você errou num Desafio. Ela volta na próxima Revisão diária sem mudar o agendamento, para confirmar o erro ou descartá-lo.",
		"help.reread.title":       "Para reler",
		"help.reread.text":        "Trechos de notas ligados a perguntas que você errou. Cada um fica na lista até você marcar como relido ou acertar a mesma Afirmação depois.",
		"help.dispute.title":      "Contestação",
		"help.dispute.text":       "Sua objeção a uma Correção que você considera errada. É preciso dizer o motivo. Ela anula a Correção, conta contra a exatidão da pergunta e o motivo vai para a IA em toda Correção seguinte da pergunta. Você também pode pedir que a pergunta seja reescrita: isso acontece logo em seguida, em segundo plano, e a nova versão entra na próxima vez que a Afirmação aparecer.",
		"help.bad_question.title": "Pergunta ruim",
		"help.bad_question.text":  "Um aviso, durante a Revisão diária ou uma Sessão de foco, de que a pergunta é ambígua, entrega a resposta, não é relevante falta contexto ou tem a resposta esperada errada. Antes de responder, o app pula a pergunta; depois, sua resposta continua valendo. Nos dois casos a pergunta é reescrita logo em seguida, em segundo plano, a partir do seu motivo, e a nova versão entra na próxima vez que a Afirmação aparecer.",

		"help.challenge.title": "Desafio",
		"help.challenge.text":  "Uma sessão voluntária, separada da Revisão diária, só com perguntas que você já viu. As respostas são conferidas na hora, sem a IA.",
		"help.levels.title":    "Níveis do Desafio",
		"help.levels.text":     "São três: 10, 15 e 20 perguntas, com 100%, 85% e 70% do tempo de leitura. Cada nível destrava com o anterior e vale mais XP.",
		"help.combo.title":     "Combo",
		"help.combo.text":      "As respostas certas seguidas com que o Desafio termina. A parte delas no total de perguntas aumenta o XP: um Desafio sem erros dobra o XP.",
		"help.record.title":    "Recorde",
		"help.record.text":     "O melhor Combo que você fez num Tópico e nível, com o tempo que sobrou como desempate. Só um novo Recorde rende XP ao repetir um nível.",

		"help.change_review.title": "Mudanças pendentes",
		"help.change_review.text":  "Tudo o que o app quer mudar nos seus arquivos, lado a lado. Nada é escrito antes de você aprovar; o que você desmarcar fica para a próxima vez.",
		"help.conflict.title":      "Conflito",
		"help.conflict.text":       "Uma mudança que mexe num trecho que você alterou depois da última leitura do app. Você resolve dentro do app, escolhendo o resultado.",
		"help.history.title":       "Histórico",
		"help.history.text":        "As mudanças que o app já aplicou em cada arquivo, que você pode comparar lado a lado e desfazer. As suas próprias edições não entram.",
		"help.matches.title":       "Afirmações para confirmar",
		"help.matches.text":        "Quando uma nota muda, o app relê o texto. As Afirmações novas que parecem iguais a uma antiga aparecem aqui; se forem a mesma, o histórico de revisão continua.",
		"help.retired.title":       "Aposentadas",
		"help.retired.text":        "Afirmações e perguntas que saíram das sessões porque a nota sumiu ou deixou de concordar com elas. Ficam guardadas até você apagá-las de vez.",

		"help.similarity.title": "Modelo de similaridade",
		"help.similarity.text":  "Um modelo pequeno que roda só neste computador. Ele reconhece Afirmações de notas editadas, renomeadas ou apagadas e procura contradições entre notas.",
		"help.ai_usage.title":   "Consumo de IA",
		"help.ai_usage.text":    "O custo estimado do que o app gastou com o provedor de IA, somando todos os seus dispositivos, ao preço de cada chamada na hora em que foi feita.",
		"help.limits.title":     "Limites",
		"help.limits.text":      "Quanto o app pode gastar por dia: tokens de IA e quantas Afirmações e conexões novas entram na Revisão diária.",
		"help.language.title":   "Idioma",
		"help.language.text":    "A língua da interface e de tudo o que o app escreve: Afirmações, perguntas e correções. Suas notas continuam no idioma em que você as escreveu.",

		// The "Como funciona" page.
		"welcome.how": "Ver como funciona",

		"how.open":            "Como funciona",
		"how.title":           "Como funciona",
		"how.lede":            "Você escreve notas; o app transforma o que elas afirmam em perguntas e acompanha o que você lembra.",
		"how.flow":            "Fluxo do app",
		"how.flow_note":       "Nota",
		"how.flow_claims":     "Afirmações",
		"how.flow_questions":  "Perguntas",
		"how.flow_review":     "Revisão diária",
		"how.flow_correction": "Correção",
		"how.flow_reread":     "Para reler",
		"how.sections":        "Seções",

		"how.notes.title": "Notas e Afirmações",
		"how.notes.text":  "Cada nota da sua Biblioteca é lida pela IA, que extrai Afirmações: frases curtas de fato, cada uma ligada ao trecho de onde saiu. As perguntas são feitas sobre as Afirmações, não sobre a nota inteira.",
		"how.notes.more":  "A cada Verificação, o app processa só o que mudou na pasta. Os Tópicos vêm das etiquetas das notas, não das pastas, e os Avisos mostram notas fora do formato esperado. Uma Afirmação consolidada é a que você já guardou o bastante para voltar com semanas de intervalo. As notas ficam sempre com você: o app só lê delas.",

		"how.review.title": "Revisão diária e blocos",
		"how.review.text":  "Todo dia, a repetição espaçada escolhe as Afirmações que você está perto de esquecer. Elas vêm em blocos de 10 perguntas para você poder parar no meio: um bloco já vale o dia e rende 20 XP.",
		"how.review.more":  "A Sequência conta os dias seguidos em que você concluiu pelo menos um exercício com pelo menos uma resposta de verdade: um bloco da Revisão diária (ou tudo o que estava na fila, se eram menos de 10), um Desafio jogado até o fim, concluído ou com o tempo esgotado, ou uma Sessão de foco. Um dia sem nada feito quebra a Sequência, mesmo que nada estivesse para hoje, a menos que um Congelar sequência o cubra.",

		"how.correction.title": "Correção, Contestação e Para reler",
		"how.correction.text":  "Você responde com suas palavras e a IA corrige, dizendo o que estava errado e apontando a nota de origem. Você não se dá nota. Se discordar, a Contestação anula a Correção.",
		"how.correction.more":  "Quando você erra, o trecho da nota vai para Para reler, no Hoje, até você marcar como relido ou acertar a Afirmação depois. Uma Pergunta ruim é pulada sem mexer no agendamento, e o app a reescreve. Um erro num Desafio vira Reconferir na próxima Revisão diária.",

		"how.gaps.title": "Lacunas",
		"how.gaps.text":  "Uma Lacuna é um link para uma nota que ainda não existe, como <code>[[pilha]]</code> sem um <code>pilha.md</code>. Ela marca um assunto que você sabe que ainda precisa estudar.",
		"how.gaps.more":  "O app as encontra a cada Verificação da pasta, olhando os links de todas as notas. Escrever a nota com esse nome fecha a Lacuna, e fechar Lacunas rende Conquistas.",

		"how.challenges.title": "Desafios, níveis, Combo e Recorde",
		"how.challenges.text":  "Um Desafio é uma sessão com tempo, que você inicia quando quiser, sobre um Tópico e só com perguntas que você já viu na Revisão diária. O tempo vem do tamanho das perguntas, e o nível só é concluído se você responder todas a tempo.",
		"how.challenges.more":  "Há três níveis: 10, 15 e 20 perguntas, com 100%, 85% e 70% do tempo de leitura, e 30, 60 e 90 de XP base. Cada nível destrava com o anterior. O Combo são os acertos seguidos com que você termina: um Desafio sem erros dobra o XP. O Recorde guarda o melhor Combo por Tópico e nível; repetir um nível só rende XP ao bater o Recorde.",

		"how.progress.title": "XP, Moedas, Missões e Conquistas",
		"how.progress.text":  "O XP mede o que você fez: 20 por bloco da Revisão diária e o valor do nível em Desafios. As Moedas vêm da primeira vez que você conclui um nível (50), de Conquistas e de Missões do dia, e você as gasta na Loja.",
		"how.progress.more":  "Todo dia há três Missões do dia, a primeira sempre concluir a Revisão diária; cada uma rende 10 Moedas, mais 10 de bônus ao fazer as três. Um Congelar sequência custa 300 Moedas e você guarda dois no máximo. O Nível do Tópico, de 1 a 5, cresce com a parte das Afirmações do Tópico que está consolidada.",

		"how.edits.title": "Mudanças nas notas",
		"how.edits.text":  "O app nunca escreve numa nota sem você aprovar. Tudo o que ele quer mudar, como acrescentar um id ou atualizar links de uma nota renomeada, espera em Mudanças pendentes.",
		"how.edits.more":  "Você revisa as mudanças lado a lado e aprova de uma vez; o que desmarcar fica para depois. O que o app aplica vai para o Histórico, de onde você pode desfazer. Se você mexeu no mesmo trecho depois da última leitura, a mudança vira um Conflito e você escolhe o resultado.",

		"how.continuity.title": "Afirmações para confirmar e Aposentadas",
		"how.continuity.text":  "Quando uma nota muda, o app relê o texto e gera Afirmações novas. As que parecem iguais a uma antiga aparecem em Afirmações para confirmar. Se forem a mesma, o histórico de revisão e as perguntas continuam; se não, a nova começa do zero.",
		"how.continuity.more":  "Se a nota some ou a pergunta deixa de combinar com o novo texto, a Afirmação ou a pergunta fica Aposentada: sai das sessões, mas fica guardada até você apagá-la de vez. O Modelo de similaridade, que roda só neste computador, ajuda a reconhecer essas Afirmações.",

		"how.language.title": "Idioma",
		"how.language.text":  "O Idioma vale para a interface e para tudo o que o app escreve: Afirmações, perguntas e correções. Suas notas continuam como você as escreveu.",
		"how.language.more":  "Ao trocar de Idioma, as Afirmações e perguntas são traduzidas e continuam as mesmas, com o agendamento, as respostas e as avaliações de antes.",

		"how.ai.title": "Consumo de IA",
		"how.ai.text":  "A IA lê as notas, escreve perguntas e corrige respostas, e isso tem custo no seu provedor. O Consumo de IA, em Configurações, mostra o valor estimado de todos os seus dispositivos.",
		"how.ai.more":  "Os Limites de Configurações seguram o gasto: tokens por dia e quantas Afirmações e conexões novas entram por dia.",

		// Opening sentences of the screens that had none.
		"today.lede":    "O que há para fazer hoje: a Revisão diária, as Missões do dia e o que reler.",
		"browser.lede":  "As notas da sua Biblioteca. Abra uma para ler e ver as Afirmações que o app tirou dela.",
		"settings.lede": "O idioma, o provedor de IA, os limites diários e o modelo que roda neste computador.",
	}
}
