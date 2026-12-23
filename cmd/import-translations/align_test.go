package main

import (
	"reflect"
	"testing"
)

func TestAlignCyrillicByText(t *testing.T) {
	uz := []string{"Qizilga", "Ikkala avtomobilga", "Hech qaysi biriga", "Sariq avtomobilga"}
	cy := []string{"Ҳеч қайси бирига", "Қизилга", "Сариқ автомобилга", "Иккала автомобилга"}
	got := align(uz, cy, 3, 2, textSim)
	if want := []int{1, 3, 0, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("align = %v, want %v", got, want)
	}
}

func TestAlignPictureLabelsInCyrillic(t *testing.T) {
	uz := []string{"A", "B", "C", "A va B"}
	cy := []string{"А ва В", "С", "А", "В"}
	got := align(uz, cy, 1, 3, textSim)
	if want := []int{2, 3, 1, 0}; !reflect.DeepEqual(got, want) {
		t.Fatalf("align = %v, want %v", got, want)
	}
}

func TestAlignRussianByMarkersAndOrder(t *testing.T) {
	uz := []string{"Faqat M1 toifali", "Faqat M2; M3; N1 toifali", "Faqat N2; N3 toifali", "Barcha toifalar"}
	ru := []string{"Только категории M2, M3, N1", "Только категории M1", "Все категории", "Только категории N2, N3"}
	got := align(uz, ru, 3, 2, markerSim)
	if want := []int{1, 0, 3, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("align = %v, want %v", got, want)
	}
	// Nothing to go by: keep the order, the correct answer still pairs up.
	plain := align([]string{"Ruxsat", "Taqiqlanadi", "Faqat kunduzi"}, []string{"Разрешено", "Запрещено", "Только днём"}, 1, 1, markerSim)
	if want := []int{0, 1, 2}; !reflect.DeepEqual(plain, want) {
		t.Fatalf("plain = %v, want %v", plain, want)
	}
	swapped := align([]string{"Ruxsat", "Taqiqlanadi", "Faqat kunduzi"}, []string{"Запрещено", "Разрешено", "Только днём"}, 1, 0, markerSim)
	if swapped[1] != 0 {
		t.Fatalf("correct answer must pair with correct answer: %v", swapped)
	}
}

func TestAlignRejectsDifferentCounts(t *testing.T) {
	if align([]string{"a", "b"}, []string{"a"}, 0, 0, textSim) != nil {
		t.Fatal("different option counts cannot be aligned")
	}
}

func TestReorderPairsByID(t *testing.T) {
	uz := map[int][]pdQuestion{61: {{ID: 1}, {ID: 2}}, 5: {{ID: 7}}}
	ru := map[int][]pdQuestion{61: {{ID: 20}, {ID: 10}}, 5: {{ID: 70}}}
	pair := map[int]map[int64]int64{61: {1: 10, 2: 20}}
	if err := reorder(uz, ru, pair); err != nil {
		t.Fatal(err)
	}
	if ru[61][0].ID != 10 || ru[61][1].ID != 20 || ru[5][0].ID != 70 {
		t.Fatalf("wrong order: %+v", ru)
	}
	if err := reorder(map[int][]pdQuestion{61: {{ID: 3}}}, ru, pair); err == nil {
		t.Fatal("an unknown question must be an error")
	}
}
