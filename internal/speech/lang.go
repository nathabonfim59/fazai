package speech

import (
	"strings"
	"unicode"
)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// Common words that belong to one language of the two. Words both use ("a", "as", "do", "no") are
// left out.
var (
	englishWords = wordSet(`i the an and is are was were be been i i'm i've it it's its this that these those you your
		of to in on at for from with by not don't didn't can can't could will would have has had here there done
		opened closed found saved sent added created moved clicked finished ready now please which what when
		new page file window email message calendar nothing all your my we they`)
	portugueseWords = wordSet(`o os um uma uns umas e é são foi foram ser está estão estava eu ele ela isso isto este
		esta esse essa você seu sua seus suas de da das dos em na nas nos ao à às para por pelo pela com não sim
		mais já aqui ali pronto feito abri fechei encontrei salvei enviei adicionei criei movi cliquei terminei
		que qual quando como agora novo nova página arquivo janela mensagem agenda nada tudo meu minha também foi
		aberto aberta enviado enviada salvo salva`)
	// otherWords keep Spanish, above all, and German, French and Italian from passing for either.
	otherWords = wordSet(`el la los las y es en un una unos con por lo del al está pero más aquí hecho listo he abierto
		usted tu ya sí muy archivo página ahora
		der die das ist und nicht ich le les est et je dans il di che sono`)
)

// guessLang says whether text is English ("en") or Portuguese ("pt"). hint is the dictation
// language, such as "pt-BR", and only settles a tie. "" means neither is likely: the text is then
// not spoken, because a voice of another language is worse than silence.
func guessLang(text, hint string) string {
	var en, pt, other int
	for _, w := range strings.FieldsFunc(strings.ToLower(strings.ReplaceAll(text, "’", "'")), func(r rune) bool {
		return !unicode.IsLetter(r) && r != '\''
	}) {
		if englishWords[w] {
			en++
		}
		if portugueseWords[w] {
			pt++
		}
		if otherWords[w] {
			other++
		}
		switch {
		case strings.ContainsAny(w, "ãõç"):
			pt++
		case strings.ContainsRune(w, 'ñ'):
			other++
		}
	}
	if strings.ContainsAny(text, "¿¡") {
		other++
	}
	switch {
	case other > en && other > pt:
		return ""
	case en > pt:
		return "en"
	case pt > en:
		return "pt"
	}
	switch lang, _, _ := strings.Cut(strings.ToLower(strings.ReplaceAll(hint, "_", "-")), "-"); lang {
	case "en", "pt":
		return lang
	}
	return ""
}
